package websocket

import (
	"context"
	"encoding/json"
	"evsys-back/entity"
	"evsys-back/impl/core"
	"evsys-back/internal/lib/sl"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Connection keepalive (P-234). A dead peer (a phone gone from the network)
// used to hold a write until the kernel gave up and was never noticed by the
// reader. The server now pings every pingPeriod and drops the connection when
// nothing, not even a pong, has come for pongWait; every write must finish
// within writeWait. Browsers and OkHttp answer pings by themselves. pingPeriod
// stays well under nginx's default proxy_read_timeout of 60 s, so the pings
// also keep a quiet connection open through the proxy.
const (
	writeWait  = 10 * time.Second
	pongWait   = 75 * time.Second
	pingPeriod = 30 * time.Second
	// sendQueue is how many messages may wait for a slow client; one more
	// closes it.
	sendQueue = 256
)

// Client represents a WebSocket connection with user state and message handling
type Client struct {
	ws           *websocket.Conn
	user         *entity.User
	core         Core
	statusReader StatusReader
	// send is never closed: a send can not panic. ctx is cancelled when the
	// client closes; the write pump and the listeners stop on it.
	send   chan []byte
	ctx    context.Context
	cancel context.CancelFunc
	// logger gets the user once signed in, while the pool may log the
	// client's overflow from another goroutine.
	logger       atomic.Pointer[slog.Logger]
	overflowed   atomic.Bool
	pool         *Pool
	id           string
	listeners    map[int]string
	subscription SubscriptionType
	isClosed     atomic.Bool // read by the listeners and the pool
	mux          sync.Mutex
	// powerUser is set once the user signs in as an admin or an operator; the
	// pool reads it from its own goroutine.
	powerUser atomic.Bool

	// keepalive, the constants above; fields so that a test can shorten them
	writeWait, pongWait, pingPeriod time.Duration
}

// NewClient creates a new WebSocket client
func NewClient(
	ws *websocket.Conn,
	pool *Pool,
	core Core,
	statusReader StatusReader,
	logger *slog.Logger,
) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		ws:           ws,
		core:         core,
		statusReader: statusReader,
		send:         make(chan []byte, sendQueue),
		ctx:          ctx,
		cancel:       cancel,
		pool:         pool,
		id:           "",
		subscription: ChargePointEvent,
		listeners:    make(map[int]string),
		mux:          sync.Mutex{},
		writeWait:    writeWait,
		pongWait:     pongWait,
		pingPeriod:   pingPeriod,
	}
	c.logger.Store(logger)
	return c
}

func (c *Client) log() *slog.Logger {
	return c.logger.Load()
}

// Start registers the client with the pool and starts the read/write pumps
func (c *Client) Start() {
	c.pool.Register(c)
	go c.writePump()
	go c.readPump()
}

// Subscription returns the client's current subscription type (implements PoolClient)
func (c *Client) Subscription() SubscriptionType {
	c.mux.Lock()
	defer c.mux.Unlock()
	return c.subscription
}

// RemoteAddr returns the remote address of the WebSocket connection (implements PoolClient)
func (c *Client) RemoteAddr() string {
	return c.ws.RemoteAddr().String()
}

// PowerUser tells whether the client signed in as an admin or an operator
// (implements PoolClient).
func (c *Client) PowerUser() bool {
	return c.powerUser.Load()
}

// SendResponse sends a simple response with status and info (implements PoolClient)
func (c *Client) SendResponse(status entity.ResponseStatus, info string) {
	response := &entity.WsResponse{
		Status: status,
		Info:   info,
		Stage:  entity.Info,
	}
	c.WsResponse(response)
}

// WsResponse marshals and queues a response for the client (implements
// PoolClient). It never blocks: a closed client drops the message, and a
// client whose queue is full is closed (P-234).
func (c *Client) WsResponse(response *entity.WsResponse) {
	if c.isClosed.Load() {
		return
	}
	data, err := json.Marshal(response)
	if err != nil {
		c.log().Error("send response", sl.Err(err))
		return
	}
	select {
	case c.send <- data:
	default:
		if c.overflowed.CompareAndSwap(false, true) {
			c.log().Warn("ws: client does not keep up, closing",
				slog.String("remote_addr", c.RemoteAddr()),
				slog.Int("queued", len(c.send)))
		}
		c.close()
	}
}

// writePump is the only writer of messages and pings. It closes the
// connection when it ends, after a close frame when the client was closed
// from elsewhere; that also ends the read pump.
func (c *Client) writePump() {
	ticker := time.NewTicker(c.pingPeriod)
	defer func() {
		ticker.Stop()
		c.close()
		_ = c.ws.Close()
	}()
	for {
		select {
		case <-c.ctx.Done():
			_ = c.ws.WriteControl(websocket.CloseMessage, []byte{}, time.Now().Add(c.writeWait))
			return
		case message := <-c.send:
			_ = c.ws.SetWriteDeadline(time.Now().Add(c.writeWait))
			if err := c.ws.WriteMessage(websocket.TextMessage, message); err != nil {
				c.log().Error("write message", sl.Err(err))
				return
			}
		case <-ticker.C:
			_ = c.ws.SetWriteDeadline(time.Now().Add(c.writeWait))
			if err := c.ws.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.log().Debug("write ping", sl.Err(err))
				return
			}
		}
	}
}

func (c *Client) readPump() {
	defer func() {
		c.close()
	}()
	// Any frame from the peer, a pong included, proves it is there.
	c.ws.SetPongHandler(func(string) error {
		return c.ws.SetReadDeadline(time.Now().Add(c.pongWait))
	})
	for {
		_ = c.ws.SetReadDeadline(time.Now().Add(c.pongWait))
		_, message, err := c.ws.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure, websocket.CloseNoStatusReceived) {
				c.log().Warn("read pump: unexpected close")
			}
			break
		}
		// the clients' own keepalive, text or binary (Android): no answer
		if string(message) == "ping" {
			continue
		}

		var userRequest entity.UserRequest
		err = json.Unmarshal(message, &userRequest)
		if err != nil {
			c.log().Error("read pump: unmarshal", sl.Err(err))
			c.SendResponse(entity.Error, "invalid request")
			continue
		}

		if err = userRequest.Validate(); err != nil {
			c.log().Error("read pump: validation", sl.Err(err))
			c.SendResponse(entity.Error, fmt.Sprintf("validation: %v", err))
			continue
		}

		if c.user == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			c.user, err = c.core.AuthenticateByToken(ctx, userRequest.Token)
			cancel()
			if err != nil {
				c.SendResponse(entity.Error, fmt.Sprintf("check token: %v", err))
				continue
			}
			c.powerUser.Store(c.user != nil && c.user.IsPowerUser())

			ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			c.id, err = c.core.UserTag(ctx, c.user)
			cancel()
			if err != nil {
				c.SendResponse(entity.Error, fmt.Sprintf("get user tag: %v", err))
				continue
			}

			if c.user != nil {
				c.logger.Store(c.log().With(
					slog.String("user", c.user.Username),
					sl.Secret("id", c.id)))
				c.log().Debug("ws: user authenticated")
			}
		}

		userRequest.Token = c.id

		// Capture time before sending the command to avoid race condition where
		// the charger starts a transaction before we record the timestamp,
		// causing the time_start >= timeStart query to miss it
		preRequestTime := time.Now()

		err = c.core.WsRequest(c.user, &userRequest)
		if err != nil {
			c.log().Error("ws: read pump", sl.Err(err))
			if r := refusalResponse(&userRequest, err); r != nil {
				c.WsResponse(r)
			}
			continue
		}

		switch userRequest.Command {
		case entity.StartTransaction:
			_, err := c.statusReader.SaveStatus(c.id, entity.StageStart, -1)
			if err == nil {
				go c.listenForTransactionStart(preRequestTime)
			}
		case entity.StopTransaction:
			_, err := c.statusReader.SaveStatus(c.id, entity.StageStop, userRequest.TransactionId)
			if err == nil {
				go c.listenForTransactionStop(preRequestTime, userRequest.TransactionId)
			}
		case entity.CheckStatus:
			userState, ok := c.statusReader.GetStatus(c.id)
			if ok {
				c.restoreUserState(userState)
			}
		case entity.ListenTransaction:
			_, err = c.statusReader.SaveStatus(c.id, entity.StageListen, userRequest.TransactionId)
			if err != nil {
				c.log().Error("read pump: save status Listen", sl.Err(err))
			}
			_, ok := c.listeners[userRequest.TransactionId]
			if !ok {
				c.mux.Lock()
				c.listeners[userRequest.TransactionId] = c.id
				c.mux.Unlock()
				go c.listenForTransactionState(userRequest.TransactionId)
			}
		case entity.StopListenTransaction:
			c.mux.Lock()
			delete(c.listeners, userRequest.TransactionId)
			c.mux.Unlock()
		case entity.ListenLog:
			// The whole evsys log, RFID tags included: staff only (P-230).
			// The refusal leaves the subscription as it was.
			if !c.PowerUser() {
				c.SendResponse(entity.Error, "log events are available to admins and operators only")
				continue
			}
			c.setSubscription(LogEvent)
		case entity.StopListenLog:
			c.stopSubscription(LogEvent)
		case entity.ListenChargePoints:
			c.setSubscription(ChargePointEvent)
		case entity.StopListenChargePoints:
			// charge point events are every connection's default: nothing to stop
		case entity.PingConnection:
			c.SendResponse(entity.Ping, fmt.Sprintf("pong %s", c.id))
		default:
			c.SendResponse(entity.Error, fmt.Sprintf("unknown command: %s", userRequest.Command))
		}

	}
}

// refusalResponse answers a start or stop that WsRequest refused or that
// failed: the clients wait for that stage and would otherwise hang. A start
// is answered like the timeout of listenForTransactionStart, with id -1 and
// the reason in the user's terms (P-245); the details are in the log only.
// A stop carries its session's id, which evsys-front routes it by, and the
// error text (P-233). Other commands get no answer.
func refusalResponse(request *entity.UserRequest, err error) *entity.WsResponse {
	switch request.Command {
	case entity.StartTransaction:
		return &entity.WsResponse{
			Status: entity.Error,
			Stage:  entity.Start,
			Info:   core.StartRefusalInfo(err),
			Id:     -1,
		}
	case entity.StopTransaction:
		return &entity.WsResponse{
			Status: entity.Error,
			Stage:  entity.Stop,
			Info:   err.Error(),
			Id:     request.TransactionId,
		}
	}
	return nil
}

func (c *Client) setSubscription(subscription SubscriptionType) {
	c.mux.Lock()
	defer c.mux.Unlock()
	c.subscription = subscription
}

// stopSubscription returns to the default subscription if the client is on
// subscription; a client already on another one keeps it.
func (c *Client) stopSubscription(subscription SubscriptionType) {
	c.mux.Lock()
	defer c.mux.Unlock()
	if c.subscription == subscription {
		c.subscription = ChargePointEvent
	}
}

func (c *Client) restoreUserState(userState *entity.UserStatus) {
	switch userState.Stage {
	case entity.StageStart:
		go c.listenForTransactionStart(userState.Time)
	case entity.StageStop:
		go c.listenForTransactionStop(userState.Time, userState.TransactionId)
	case entity.StageListen:
		_, ok := c.listeners[userState.TransactionId]
		if !ok {
			c.mux.Lock()
			c.listeners[userState.TransactionId] = userState.UserId
			c.mux.Unlock()
			go c.listenForTransactionState(userState.TransactionId)
		}
	}
}

// close is idempotent and never waits: it stops the write pump and the
// listeners and leaves the pool, whose Unregister does not wait for a
// delivery. The write pump closes the connection.
func (c *Client) close() {
	if c.isClosed.CompareAndSwap(false, true) {
		c.cancel()
		c.pool.Unregister(c)
	}
}

// IsClosed returns whether the client connection is closed
func (c *Client) IsClosed() bool {
	return c.isClosed.Load()
}

// ID returns the client's user tag ID
func (c *Client) ID() string {
	return c.id
}

// Listeners returns the map of active transaction listeners
func (c *Client) Listeners() map[int]string {
	c.mux.Lock()
	defer c.mux.Unlock()
	return c.listeners
}
