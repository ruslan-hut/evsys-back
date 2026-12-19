package websocket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"evsys-back/entity"
	"evsys-back/impl/core"
	database_mock "evsys-back/impl/database-mock"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-230: who is subscribed (owner / another user / operator / admin, and a
// connection that has not signed in) against what each subscription gives.
// The connections are real WebSocket clients of a real Client and Pool; the
// ownership decision is the real core.Core over the mock database.

const (
	wsTxId     = 8301
	wsOwnerId  = "user-owner"
	wsTag      = "04A1B2C39A32"
	wsTagShown = "••••9A32"
	wsPrice    = 420
)

var wsUsers = map[string]*entity.User{
	"tok-owner":    {UserId: wsOwnerId, Username: "owner"},
	"tok-stranger": {UserId: "user-stranger", Username: "stranger"},
	"tok-operator": {UserId: "op-1", Username: "op", Role: "operator"},
	"tok-admin":    {UserId: "admin-1", Username: "admin", Role: "admin"},
}

// testCore signs users in by a fixed token and leaves the ownership decision
// to the real core.
type testCore struct {
	*core.Core
}

func (c testCore) AuthenticateByToken(_ context.Context, token string) (*entity.User, error) {
	u, ok := wsUsers[token]
	if !ok {
		return nil, fmt.Errorf("unknown token")
	}
	return u, nil
}

func (c testCore) UserTag(_ context.Context, user *entity.User) (string, error) {
	return "tag-" + user.UserId, nil
}

func (c testCore) WsRequest(*entity.User, *entity.UserRequest) error { return nil }

// testStatusReader gives every listener one priced meter value per tick.
type testStatusReader struct{}

func (testStatusReader) GetTransactionAfter(context.Context, string, time.Time) (*entity.Transaction, error) {
	return &entity.Transaction{TransactionId: -1}, nil
}
func (testStatusReader) GetTransaction(context.Context, int) (*entity.Transaction, error) {
	return &entity.Transaction{}, nil
}
func (testStatusReader) GetLastMeterValues(_ context.Context, id int, from time.Time) ([]entity.TransactionMeter, error) {
	return []entity.TransactionMeter{{
		Id: id, Value: 5000, PowerRate: 7000, ConsumedEnergy: 5000, BatteryLevel: 40,
		Price: wsPrice, Minute: 12, Time: from.Add(time.Millisecond), Measurand: "Energy.Active.Import.Register",
	}}, nil
}
func (testStatusReader) SaveStatus(string, entity.Stage, int) (time.Time, error) {
	return time.Now(), nil
}
func (testStatusReader) GetStatus(string) (*entity.UserStatus, bool) { return nil, false }
func (testStatusReader) ClearStatus(string)                          {}
func (testStatusReader) ReadLogAfter(context.Context, time.Time) ([]*entity.FeatureMessage, error) {
	return nil, nil
}

// TestMain shortens the listener's intervals once: listeners of an earlier
// test may still be running when the next one starts.
func TestMain(m *testing.M) {
	transactionStateStep = 100 * time.Millisecond
	meterValuePause = 0
	os.Exit(m.Run())
}

func newTestServer(t *testing.T) (*httptest.Server, *Pool) {
	t.Helper()
	db := database_mock.NewMockDB()
	db.SeedChargeState(&entity.ChargeState{
		TransactionId: wsTxId,
		ChargePointId: "PE00003",
		IdTag:         wsTag,
		UserTag:       &entity.UserTag{UserId: wsOwnerId, IdTag: wsTag},
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := testCore{core.New(logger, db)}

	pool := NewPool(logger)
	go pool.Start()
	upgrader := gws.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		NewClient(conn, pool, c, testStatusReader{}, logger).Start()
	}))
	t.Cleanup(srv.Close)
	return srv, pool
}

type wsConn struct {
	t    *testing.T
	conn *gws.Conn
}

func dial(t *testing.T, srv *httptest.Server) *wsConn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := gws.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	c := &wsConn{t: t, conn: conn}
	// The pool greets every new connection.
	c.next(func(r map[string]any) bool { return r["status"] == string(entity.Ping) })
	return c
}

func (c *wsConn) send(token string, command entity.CommandName, transactionId int) {
	c.t.Helper()
	require.NoError(c.t, c.conn.WriteJSON(map[string]any{
		"token": token, "command": command, "transaction_id": transactionId,
	}))
}

// next returns the first message that match accepts, failing after 3 s.
func (c *wsConn) next(match func(map[string]any) bool) map[string]any {
	c.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		require.NoError(c.t, c.conn.SetReadDeadline(deadline))
		_, data, err := c.conn.ReadMessage()
		require.NoError(c.t, err, "no matching message")
		var r map[string]any
		require.NoError(c.t, json.Unmarshal(data, &r))
		if match(r) {
			return r
		}
	}
}

// none fails when a message that match accepts arrives within d.
func (c *wsConn) none(d time.Duration, match func(map[string]any) bool) {
	c.t.Helper()
	deadline := time.Now().Add(d)
	for {
		require.NoError(c.t, c.conn.SetReadDeadline(deadline))
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return // the deadline passed
		}
		var r map[string]any
		require.NoError(c.t, json.Unmarshal(data, &r))
		assert.False(c.t, match(r), "unexpected message: %s", data)
	}
}

// signIn sends a command that changes nothing, so that the connection has a
// user before the test starts.
func (c *wsConn) signIn(token string) {
	c.t.Helper()
	c.send(token, entity.PingConnection, 0)
	c.next(func(r map[string]any) bool { return r["status"] == string(entity.Ping) })
}

func stage(s entity.ResponseStage) func(map[string]any) bool {
	return func(r map[string]any) bool { return r["stage"] == string(s) }
}

var wsRequesters = []struct {
	name      string
	token     string
	fullView  bool // ListenTransaction with the price
	staff     bool // log-event, RFID unmasked
	anonymous bool // never signed in
}{
	{"owner", "tok-owner", true, false, false},
	{"other user", "tok-stranger", false, false, false},
	{"operator", "tok-operator", true, true, false},
	{"admin", "tok-admin", true, true, false},
	{"not signed in", "", false, false, true},
}

func TestListenTransactionPrivacy(t *testing.T) {
	srv, _ := newTestServer(t)
	for _, rq := range wsRequesters {
		if rq.anonymous {
			continue // a command needs a token
		}
		t.Run(rq.name, func(t *testing.T) {
			c := dial(t, srv)
			c.send(rq.token, entity.ListenTransaction, wsTxId)
			r := c.next(func(r map[string]any) bool { return r["status"] == string(entity.Value) })

			assert.EqualValues(t, wsTxId, r["id"])
			// Energy, power and SoC are for everyone, as on /info.
			assert.EqualValues(t, 5000, r["power"])
			assert.EqualValues(t, 7000, r["power_rate"])
			assert.EqualValues(t, 40, r["soc"])
			mv, ok := r["meter_value"].(map[string]any)
			require.True(t, ok)
			assert.EqualValues(t, 5000, mv["consumed_energy"])
			if rq.fullView {
				assert.EqualValues(t, wsPrice, r["price"])
				assert.EqualValues(t, wsPrice, mv["price"])
			} else {
				// price has omitempty on the response: absent, read as 0 by the
				// clients; meter_value.price keeps its key with 0.
				_, has := r["price"]
				assert.False(t, has, "price must not be sent")
				p, has := mv["price"]
				assert.True(t, has, "meter_value keeps its shape")
				assert.EqualValues(t, 0, p)
			}
		})
	}
}

func TestListenLogAccess(t *testing.T) {
	srv, pool := newTestServer(t)
	for _, rq := range wsRequesters {
		if rq.anonymous {
			continue
		}
		t.Run(rq.name, func(t *testing.T) {
			c := dial(t, srv)
			c.send(rq.token, entity.ListenLog, 0)
			if !rq.staff {
				r := c.next(func(r map[string]any) bool { return r["status"] == string(entity.Error) })
				assert.Equal(t, string(entity.Info), r["stage"])
				assert.Contains(t, r["info"], "admins and operators only")
			} else {
				// No answer to a granted ListenLog: wait until the pool sees
				// the subscription by sending a ping after it.
				c.signIn(rq.token)
			}
			pool.SendLogEvent(&entity.WsResponse{
				Status: entity.Event, Stage: entity.LogEvent,
				Info: "id tag: " + wsTag + "; status: Accepted", Data: `{"text":"id tag: ` + wsTag + `"}`,
			})
			if rq.staff {
				r := c.next(stage(entity.LogEvent))
				assert.Contains(t, r["info"], wsTag)
			} else {
				c.none(300*time.Millisecond, stage(entity.LogEvent))
			}
		})
	}
}

func TestChargePointEventRFID(t *testing.T) {
	srv, pool := newTestServer(t)
	texts := []struct{ format, text, masked string }{
		{"1.6 Authorize", "id tag: " + wsTag + "; status: Accepted", "id tag: " + wsTagShown + "; status: Accepted"},
		{"1.6 RemoteStart", "remote start transaction on connector: 1; for id: " + wsTag,
			"remote start transaction on connector: 1; for id: " + wsTagShown},
		{"2.0.1 Authorize", "v2.0.1: idToken=" + wsTag + " (ISO14443)", "v2.0.1: idToken=" + wsTagShown + " (ISO14443)"},
		{"no tag", "connector 1: Charging", "connector 1: Charging"},
	}
	for _, rq := range wsRequesters {
		t.Run(rq.name, func(t *testing.T) {
			c := dial(t, srv) // charge-point-event is on by default
			if !rq.anonymous {
				c.signIn(rq.token)
			}
			for _, tx := range texts {
				pool.SendChpEvent(&entity.WsResponse{
					Status: entity.Event, Stage: entity.ChargePointEvent, Data: "PE00003", Info: tx.text,
				})
				r := c.next(stage(entity.ChargePointEvent))
				assert.Equal(t, "PE00003", r["data"], tx.format)
				if rq.staff {
					assert.Equal(t, tx.text, r["info"], tx.format)
				} else {
					assert.Equal(t, tx.masked, r["info"], tx.format)
				}
			}
		})
	}
}

// The pool masks a copy: staff get the original even when a masked copy went
// out first, and the message the broadcaster made is not changed.
func TestMaskedChpEventIsACopy(t *testing.T) {
	msg := &entity.WsResponse{Status: entity.Event, Stage: entity.ChargePointEvent, Info: "id tag: " + wsTag + "; status: Accepted"}
	masked := maskedChpEvent(msg)
	assert.Equal(t, "id tag: "+wsTag+"; status: Accepted", msg.Info)
	assert.Equal(t, "id tag: "+wsTagShown+"; status: Accepted", masked.Info)
}

// evsys-front unsubscribes on leaving a page: the commands are accepted and
// StopListenLog ends the log events.
func TestStopListen(t *testing.T) {
	srv, pool := newTestServer(t)
	logEvent := &entity.WsResponse{Status: entity.Event, Stage: entity.LogEvent, Info: "log"}
	chpEvent := &entity.WsResponse{Status: entity.Event, Stage: entity.ChargePointEvent, Info: "chp"}

	c := dial(t, srv)
	// sendOk sends a command, then a ping, and fails on any error before the pong
	sendOk := func(command entity.CommandName) {
		t.Helper()
		c.send("tok-admin", command, 0)
		c.send("tok-admin", entity.PingConnection, 0)
		c.next(func(r map[string]any) bool {
			require.NotEqual(t, string(entity.Error), r["status"], "answer to %s: %v", command, r)
			return r["status"] == string(entity.Ping)
		})
	}

	sendOk(entity.ListenLog)
	pool.SendLogEvent(logEvent)
	c.next(stage(entity.LogEvent))

	sendOk(entity.StopListenChargePoints)
	pool.SendLogEvent(logEvent)
	c.next(stage(entity.LogEvent))

	sendOk(entity.StopListenLog)
	pool.SendLogEvent(logEvent)
	pool.SendChpEvent(chpEvent)
	c.next(func(r map[string]any) bool {
		require.NotEqual(t, string(entity.LogEvent), r["stage"], "log event after StopListenLog")
		return stage(entity.ChargePointEvent)(r)
	})
}
