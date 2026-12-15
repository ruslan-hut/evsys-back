package websocket

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"evsys-back/entity"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// P-234: a client that stops reading must not stop the pool. The stuck
// connection fills its kernel buffers and its send queue, then it breaks (its
// socket is closed, so the server's write fails). Before the fix the pool sat
// in a blocking send to that client while the client's close waited for the
// pool's unregister: every other client stopped getting events, and
// SendChpEvent never returned.
func TestPoolSurvivesStuckClient(t *testing.T) {
	srv, pool := newTestServer(t)

	stuck := dialRaw(t, srv) // never reads
	fast := dial(t, srv)

	const total = 600
	payload := strings.Repeat("x", 64<<10) // fills the buffers in a few hundred events

	var received atomic.Int64
	readErr := make(chan error, 1)
	go func() {
		want := 0
		for want < total {
			_ = fast.conn.SetReadDeadline(time.Now().Add(20 * time.Second))
			_, data, err := fast.conn.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			var r map[string]any
			if json.Unmarshal(data, &r) != nil || r["stage"] != string(entity.ChargePointEvent) {
				continue
			}
			if r["data"] != strconv.Itoa(want) {
				readErr <- &orderError{want: want, got: r["data"]}
				return
			}
			want++
			received.Store(int64(want))
		}
		readErr <- nil
	}()

	// The stuck connection breaks while the events keep coming.
	go func() {
		time.Sleep(2 * time.Second)
		_ = stuck.UnderlyingConn().Close()
	}()

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for i := 0; i < total; i++ {
			// keep the fast client a little behind, never near its own limit
			for received.Load() < int64(i-32) {
				time.Sleep(time.Millisecond)
			}
			pool.SendChpEvent(&entity.WsResponse{
				Status: entity.Event,
				Stage:  entity.ChargePointEvent,
				Data:   strconv.Itoa(i),
				Info:   payload,
			})
		}
	}()

	select {
	case <-sent:
	case <-time.After(20 * time.Second):
		t.Fatalf("pool hung: SendChpEvent blocked after %d of %d events reached the fast client", received.Load(), total)
	}
	select {
	case err := <-readErr:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatalf("fast client got %d of %d events", received.Load(), total)
	}
}

type orderError struct {
	want int
	got  any
}

func (e *orderError) Error() string {
	return "event out of order: want " + strconv.Itoa(e.want) + ", got " + toString(e.got)
}

func toString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// dialRaw connects without reading anything, not even the greeting.
func dialRaw(t *testing.T, srv *httptest.Server) *gws.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := gws.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}
