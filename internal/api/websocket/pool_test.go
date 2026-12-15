package websocket

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"evsys-back/entity"
	"evsys-back/impl/core"
	database_mock "evsys-back/impl/database-mock"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-234: the pool and the client under load, slow and dead peers.

// syncBuffer is a log sink the clients may write from any goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newPoolServer is newTestServer with a logger of the test's choice and a
// hook to change a client before it starts (shorter keepalive).
func newPoolServer(t *testing.T, logger *slog.Logger, tweak func(*Client)) (*httptest.Server, *Pool) {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	c := testCore{core.New(logger, database_mock.NewMockDB())}
	pool := NewPool(logger)
	upgrader := gws.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := NewClient(conn, pool, c, testStatusReader{}, logger)
		if tweak != nil {
			tweak(client)
		}
		client.Start()
	}))
	t.Cleanup(srv.Close)
	return srv, pool
}

func eventually(t *testing.T, d time.Duration, cond func() bool, msg string, args ...any) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf(msg, args...)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// chpReader counts the charge point events a connection gets, checking their
// order.
type chpReader struct {
	got  atomic.Int64
	errs chan error
}

func readChpEvents(conn *gws.Conn, total int) *chpReader {
	r := &chpReader{errs: make(chan error, 1)}
	go func() {
		for want := 0; want < total; {
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				r.errs <- err
				return
			}
			var m map[string]any
			if json.Unmarshal(data, &m) != nil || m["stage"] != string(entity.ChargePointEvent) {
				continue
			}
			if m["data"] != strconv.Itoa(want) {
				r.errs <- &orderError{want: want, got: m["data"]}
				return
			}
			want++
			r.got.Store(int64(want))
		}
		r.errs <- nil
	}()
	return r
}

func TestSlowClientDoesNotDelayOthers(t *testing.T) {
	logs := &syncBuffer{}
	srv, pool := newPoolServer(t, slog.New(slog.NewTextHandler(logs, nil)), nil)

	_ = dialRaw(t, srv) // reads nothing, ever
	const fastClients, total = 3, 600
	readers := make([]*chpReader, fastClients)
	for i := range readers {
		readers[i] = readChpEvents(dial(t, srv).conn, total)
	}
	eventually(t, 2*time.Second, func() bool { return pool.size() == fastClients+1 }, "clients not registered")

	payload := strings.Repeat("x", 64<<10)
	slowest := func() int64 {
		low := readers[0].got.Load()
		for _, r := range readers[1:] {
			low = min(low, r.got.Load())
		}
		return low
	}
	start := time.Now()
	for i := 0; i < total; i++ {
		for slowest() < int64(i-32) {
			require.Less(t, time.Since(start), 20*time.Second, "fast clients stalled at %d", slowest())
			time.Sleep(time.Millisecond)
		}
		pool.SendChpEvent(&entity.WsResponse{
			Status: entity.Event, Stage: entity.ChargePointEvent, Data: strconv.Itoa(i), Info: payload,
		})
	}
	for i, r := range readers {
		select {
		case err := <-r.errs:
			require.NoError(t, err, "fast client %d", i)
		case <-time.After(10 * time.Second):
			t.Fatalf("fast client %d got %d of %d", i, r.got.Load(), total)
		}
	}

	// the stuck client overflowed: closed, out of the pool, logged once
	eventually(t, 5*time.Second, func() bool { return pool.size() == fastClients }, "stuck client still in the pool")
	assert.Equal(t, 1, strings.Count(logs.String(), "does not keep up"), logs.String())
	assert.Contains(t, logs.String(), "remote_addr=127.0.0.1:")
}

// Many clients sign in, subscribe, start listeners and leave while the pool
// delivers events. Run with -race -count=20: no panic, no race, no hang.
func TestPoolConcurrentClients(t *testing.T) {
	srv, pool := newPoolServer(t, nil, nil)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	stop := make(chan struct{})
	var senders sync.WaitGroup
	senders.Add(2)
	go func() {
		defer senders.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			pool.SendChpEvent(&entity.WsResponse{Status: entity.Event, Stage: entity.ChargePointEvent,
				Data: "PE00003", Info: "Authorize: id tag: 04A1B2C39A32 " + strconv.Itoa(i)})
		}
	}()
	go func() {
		defer senders.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			pool.SendLogEvent(&entity.WsResponse{Status: entity.Event, Stage: entity.LogEvent, Info: "log"})
			time.Sleep(100 * time.Microsecond)
		}
	}()

	tokens := []string{"tok-owner", "tok-stranger", "tok-operator", "tok-admin", ""}
	commands := []entity.CommandName{entity.ListenTransaction, entity.StartTransaction, entity.StopTransaction,
		entity.ListenLog, entity.ListenChargePoints, entity.PingConnection, entity.StopListenTransaction, entity.CheckStatus}

	var clients sync.WaitGroup
	for n := 0; n < 30; n++ {
		clients.Add(1)
		go func(n int) {
			defer clients.Done()
			rnd := rand.New(rand.NewSource(int64(n)))
			conn, _, err := gws.DefaultDialer.Dial(url, nil)
			if !assert.NoError(t, err) {
				return
			}
			defer conn.Close()
			reading := n%3 != 0 // every third client never reads
			if reading {
				go func() {
					for {
						if _, _, err := conn.ReadMessage(); err != nil {
							return
						}
					}
				}()
			}
			token := tokens[n%len(tokens)]
			for i := 0; i < 5+rnd.Intn(10); i++ {
				_ = conn.WriteJSON(map[string]any{
					"token": token, "command": commands[rnd.Intn(len(commands))], "transaction_id": wsTxId,
					"charge_point_id": "PE00003", "connector_id": 1,
				})
				time.Sleep(time.Duration(rnd.Intn(20)) * time.Millisecond)
			}
			if rnd.Intn(2) == 0 {
				_ = conn.WriteMessage(gws.CloseMessage, gws.FormatCloseMessage(gws.CloseNormalClosure, ""))
			}
		}(n)
	}

	done := make(chan struct{})
	go func() { clients.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("clients hung")
	}
	eventually(t, 5*time.Second, func() bool { return pool.size() == 0 }, "%d clients left in the pool", pool.size())
	close(stop)
	senders.Wait()
}

// After a client leaves, its pumps and listeners end: the goroutine count
// comes back. Before the fix the start and stop listeners noticed a closed
// client only on their next tick, 2 and 3 s later.
func TestClientGoroutinesEnd(t *testing.T) {
	srv, pool := newPoolServer(t, nil, nil)
	// leftovers of earlier tests may still be ending
	time.Sleep(200 * time.Millisecond)
	before := runtime.NumGoroutine()

	conns := make([]*wsConn, 10)
	for i := range conns {
		c := dial(t, srv)
		c.signIn("tok-owner")
		c.send("tok-owner", entity.ListenTransaction, wsTxId)
		c.send("tok-owner", entity.StartTransaction, 0)
		c.send("tok-owner", entity.StopTransaction, wsTxId)
		c.next(func(r map[string]any) bool { return r["status"] == string(entity.Value) }) // the listeners run
		conns[i] = c
	}
	require.Greater(t, runtime.NumGoroutine(), before+10*4)

	for _, c := range conns {
		_ = c.conn.Close()
	}
	eventually(t, 1500*time.Millisecond, func() bool { return pool.size() == 0 && runtime.NumGoroutine() <= before+2 },
		"goroutines: %d before, %d after close", before, runtime.NumGoroutine())
}

// A peer that answers no ping is dropped after pongWait; one that reads (and
// so answers pings, as browsers and OkHttp do) stays, and the clients' own
// "ping", text or binary, still gets no answer and keeps the connection.
func TestKeepalive(t *testing.T) {
	short := func(c *Client) {
		c.pingPeriod = 50 * time.Millisecond
		c.pongWait = 300 * time.Millisecond
		c.writeWait = time.Second
	}
	srv, pool := newPoolServer(t, nil, short)

	t.Run("dead peer dropped", func(t *testing.T) {
		_ = dialRaw(t, srv) // never reads, so never answers a ping
		eventually(t, 500*time.Millisecond, func() bool { return pool.size() == 1 }, "not registered")
		eventually(t, 2*time.Second, func() bool { return pool.size() == 0 }, "dead peer still in the pool")
	})

	t.Run("live peer kept", func(t *testing.T) {
		c := dial(t, srv)
		pings := make(chan struct{}, 100)
		def := c.conn.PingHandler()
		c.conn.SetPingHandler(func(data string) error {
			pings <- struct{}{}
			return def(data) // the pong
		})
		c.signIn("tok-owner")
		require.NoError(t, c.conn.WriteMessage(gws.TextMessage, []byte("ping")))
		require.NoError(t, c.conn.WriteMessage(gws.BinaryMessage, []byte("ping")))
		// three pong waits pass; the client's "ping" gets no answer
		// (a read timeout ends a gorilla connection: nothing is read after it)
		c.none(time.Second, func(map[string]any) bool { return true })
		assert.Equal(t, 1, pool.size(), "live peer dropped")
		assert.GreaterOrEqual(t, len(pings), 5, "server pings")
	})
}
