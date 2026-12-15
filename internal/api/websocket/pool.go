package websocket

import (
	"evsys-back/entity"
	"fmt"
	"log/slog"
	"sync"
)

// PoolClient defines the interface that clients must implement to work with the Pool
type PoolClient interface {
	Subscription() SubscriptionType
	// SendResponse and WsResponse queue a message for the client and return
	// at once: they never wait for the connection. A client that cannot keep
	// up closes itself (P-234).
	SendResponse(status entity.ResponseStatus, info string)
	WsResponse(response *entity.WsResponse)
	RemoteAddr() string
	// PowerUser tells whether the client signed in as an admin or an
	// operator: they get the log and the RFID tags in it unmasked (P-230).
	PowerUser() bool
}

// Pool manages WebSocket client connections and message broadcasting.
//
// The pool has no goroutine of its own (P-234). It used to run one loop that
// both delivered events and took unregistrations over unbuffered channels;
// a delivery stuck on one client's full queue and that client's close
// waiting for its unregister blocked each other, and the whole pool with
// them. Now the client set is guarded by mu, held only to add, remove or copy
// clients, and delivery runs on a copy outside mu with sends that never
// block. Unregister therefore never waits for a delivery, also when a
// delivery itself closes an overflowing client.
type Pool struct {
	mu      sync.RWMutex
	clients map[PoolClient]struct{}
	// order keeps one order of the greeting and the events for every
	// client, as the single loop did.
	order  sync.Mutex
	logger *slog.Logger
}

// NewPool creates a new WebSocket connection pool
func NewPool(logger *slog.Logger) *Pool {
	return &Pool{
		clients: make(map[PoolClient]struct{}),
		logger:  logger,
	}
}

// Start is kept for its callers: the pool needs no goroutine any more.
func (p *Pool) Start() {}

// Register adds a client to the pool and greets it.
func (p *Pool) Register(client PoolClient) {
	p.order.Lock()
	defer p.order.Unlock()
	p.mu.Lock()
	p.clients[client] = struct{}{}
	p.mu.Unlock()
	client.SendResponse(entity.Ping, "new connection")
}

// Unregister removes a client from the pool. It never waits for a delivery.
func (p *Pool) Unregister(client PoolClient) {
	p.mu.Lock()
	_, ok := p.clients[client]
	delete(p.clients, client)
	total := len(p.clients)
	p.mu.Unlock()
	if !ok {
		p.logger.Warn(fmt.Sprintf("pool: unregistered unknown %s: total connections: %v", client.RemoteAddr(), total))
	}
}

// size is the number of registered clients.
func (p *Pool) size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.clients)
}

func (p *Pool) snapshot() []PoolClient {
	p.mu.RLock()
	defer p.mu.RUnlock()
	list := make([]PoolClient, 0, len(p.clients))
	for client := range p.clients {
		list = append(list, client)
	}
	return list
}

// SendLogEvent sends a log event to all clients subscribed to LogEvent
func (p *Pool) SendLogEvent(message *entity.WsResponse) {
	p.order.Lock()
	defer p.order.Unlock()
	// ListenLog already refuses anyone else; checked again here so
	// that no other way to the subscription can open the log.
	for _, client := range p.snapshot() {
		if client.Subscription() == LogEvent && client.PowerUser() {
			client.WsResponse(message)
		}
	}
}

// SendChpEvent sends a charge point event to all clients subscribed to ChargePointEvent
func (p *Pool) SendChpEvent(message *entity.WsResponse) {
	p.order.Lock()
	defer p.order.Unlock()
	var masked *entity.WsResponse
	for _, client := range p.snapshot() {
		if client.Subscription() != ChargePointEvent {
			continue
		}
		if client.PowerUser() {
			client.WsResponse(message)
			continue
		}
		if masked == nil {
			masked = maskedChpEvent(message)
		}
		client.WsResponse(masked)
	}
}

// maskedChpEvent is the charge point event as a user who is not an admin or
// an operator gets it: the RFID tag in the log text masked (P-230).
func maskedChpEvent(message *entity.WsResponse) *entity.WsResponse {
	m := *message
	m.Info = maskIdTags(message.Info)
	return &m
}
