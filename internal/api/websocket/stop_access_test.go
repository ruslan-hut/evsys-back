package websocket

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"evsys-back/entity"
	"evsys-back/impl/core"
	database_mock "evsys-back/impl/database-mock"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-233: StopTransaction over a real WebSocket, with the real Core deciding
// and a fake central system counting what reaches it.

const (
	wsStopCp      = "PE00003"
	wsStopConn    = 2
	wsStopTx      = 8401
	wsStopDoneTx  = 8402
	wsStopOtherTx = 8403 // the owner's, on connector 1
)

type countingCS struct {
	mux      sync.Mutex
	commands []*entity.CentralSystemCommand
}

func (f *countingCS) SendCommand(command *entity.CentralSystemCommand) *entity.CentralSystemResponse {
	f.mux.Lock()
	defer f.mux.Unlock()
	f.commands = append(f.commands, command)
	return &entity.CentralSystemResponse{Status: entity.Success}
}

func (f *countingCS) count() int {
	f.mux.Lock()
	defer f.mux.Unlock()
	return len(f.commands)
}

// stopCore signs users in like testCore but leaves WsRequest to the real core.
type stopCore struct {
	*core.Core
}

func (c stopCore) AuthenticateByToken(ctx context.Context, token string) (*entity.User, error) {
	return testCore{}.AuthenticateByToken(ctx, token)
}

func (c stopCore) UserTag(ctx context.Context, user *entity.User) (string, error) {
	return testCore{}.UserTag(ctx, user)
}

func newStopServer(t *testing.T) (*httptest.Server, *countingCS) {
	t.Helper()
	db := database_mock.NewMockDB()
	ownerTag := &entity.UserTag{UserId: wsOwnerId, IdTag: wsTag}
	db.SeedTransaction(&entity.Transaction{TransactionId: wsStopTx, ChargePointId: wsStopCp, ConnectorId: wsStopConn, IdTag: wsTag, UserTag: ownerTag})
	db.SeedTransaction(&entity.Transaction{TransactionId: wsStopDoneTx, ChargePointId: wsStopCp, ConnectorId: wsStopConn, IdTag: wsTag, UserTag: ownerTag, IsFinished: true})
	db.SeedTransaction(&entity.Transaction{TransactionId: wsStopOtherTx, ChargePointId: wsStopCp, ConnectorId: 1, IdTag: wsTag, UserTag: ownerTag})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cs := &countingCS{}
	cr := core.New(logger, db)
	cr.SetCentralSystem(cs)

	pool := NewPool(logger)
	go pool.Start()
	upgrader := gws.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		NewClient(conn, pool, stopCore{cr}, testStatusReader{}, logger).Start()
	}))
	t.Cleanup(srv.Close)
	return srv, cs
}

func (c *wsConn) sendStop(token, cp string, conn, tx int) {
	c.t.Helper()
	require.NoError(c.t, c.conn.WriteJSON(map[string]any{
		"token": token, "command": entity.StopTransaction,
		"charge_point_id": cp, "connector_id": conn, "transaction_id": tx,
	}))
}

func stopError(r map[string]any) bool {
	return r["status"] == string(entity.Error) && r["stage"] == string(entity.Stop)
}

func TestStopTransactionAccess(t *testing.T) {
	allowed := map[string]bool{"owner": true, "other user": false, "operator": true, "admin": true}
	for _, rq := range wsRequesters {
		if rq.anonymous {
			continue // a command needs a token
		}
		t.Run(rq.name, func(t *testing.T) {
			srv, cs := newStopServer(t)
			c := dial(t, srv)
			c.signIn(rq.token)
			c.sendStop(rq.token, wsStopCp, wsStopConn, wsStopTx)
			if allowed[rq.name] {
				c.none(300*time.Millisecond, stopError)
				assert.Equal(t, 1, cs.count())
				return
			}
			r := c.next(stopError)
			assert.EqualValues(t, wsStopTx, r["id"], "id routes the refusal to the session's channel in evsys-front")
			assert.Contains(t, r["info"], "not your session")
			assert.Zero(t, cs.count(), "the command must not reach the central system")
		})
	}
}

func TestStopTransactionSessionMismatch(t *testing.T) {
	cases := []struct {
		name   string
		conn   int
		tx     int
		reason string
	}{
		{"another connector", 1, wsStopTx, "is not on"},
		{"the pair runs another session", wsStopConn, wsStopOtherTx, "is not on"},
		{"finished session", wsStopConn, wsStopDoneTx, "already finished"},
		{"session does not exist", wsStopConn, 8499, "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, cs := newStopServer(t)
			c := dial(t, srv)
			c.signIn("tok-owner")
			c.sendStop("tok-owner", wsStopCp, tc.conn, tc.tx)
			r := c.next(stopError)
			assert.EqualValues(t, tc.tx, r["id"])
			assert.Contains(t, r["info"], tc.reason)
			assert.Zero(t, cs.count())

			// staff are not held to the pair (P-233 decision)
			admin := dial(t, srv)
			admin.signIn("tok-admin")
			admin.sendStop("tok-admin", wsStopCp, tc.conn, tc.tx)
			admin.none(300*time.Millisecond, stopError)
			assert.Equal(t, 1, cs.count())
		})
	}
}
