package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	database_mock "evsys-back/impl/database-mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-233: who may stop a session, and who may start one on a given tag over
// /csc. The fake central system counts what reaches it; the access rule is the
// real Authenticator and the real Core over the mock database.

const (
	stopCp       = "PE00003"
	stopConn     = 2
	stopTx       = 9301 // running, owner by user_tag
	stopTagTx    = 9302 // running, no user_tag: owner by registered id_tag
	stopDoneTx   = 9303 // finished, owner's
	stopOtherTx  = 9304 // running on connector 1 of the same station, owner's
	stopMissing  = 9399
	stopOwnerId  = "user-owner"
	stopOwnerTag = "04A1B2C39A32"
)

// countingCS records every command that reaches the central system.
type countingCS struct {
	mux      sync.Mutex
	commands []*entity.CentralSystemCommand
}

func (f *countingCS) SendCommand(command *entity.CentralSystemCommand) *entity.CentralSystemResponse {
	f.mux.Lock()
	defer f.mux.Unlock()
	f.commands = append(f.commands, command)
	return &entity.CentralSystemResponse{Status: entity.Success, Info: `{"status":"Accepted"}`}
}

func (f *countingCS) count() int {
	f.mux.Lock()
	defer f.mux.Unlock()
	return len(f.commands)
}

var stopUsers = map[string]*entity.User{
	"owner":      {UserId: stopOwnerId, Username: "owner", Role: "user"},
	"other user": {UserId: "user-stranger", Username: "stranger", Role: "user"},
	"operator":   {UserId: "op-1", Username: "op", Role: "operator"},
	"admin":      {UserId: "admin-1", Username: "admin", Role: "admin"},
}

func newStopCore(t *testing.T) (*Core, *countingCS) {
	t.Helper()
	db := database_mock.NewMockDB()
	ownerTag := &entity.UserTag{UserId: stopOwnerId, IdTag: stopOwnerTag, Username: "owner"}
	db.SeedTransaction(&entity.Transaction{TransactionId: stopTx, ChargePointId: stopCp, ConnectorId: stopConn, IdTag: stopOwnerTag, UserTag: ownerTag})
	db.SeedTransaction(&entity.Transaction{TransactionId: stopTagTx, ChargePointId: stopCp, ConnectorId: stopConn, IdTag: stopOwnerTag})
	db.SeedTransaction(&entity.Transaction{TransactionId: stopDoneTx, ChargePointId: stopCp, ConnectorId: stopConn, IdTag: stopOwnerTag, UserTag: ownerTag, IsFinished: true})
	db.SeedTransaction(&entity.Transaction{TransactionId: stopOtherTx, ChargePointId: stopCp, ConnectorId: 1, IdTag: stopOwnerTag, UserTag: ownerTag})
	// registered in lower case: the id_tag match is case-insensitive, as in
	// the transactions list
	require.NoError(t, db.AddUserTag(context.Background(),
		&entity.UserTag{UserId: stopOwnerId, IdTag: "04a1b2c39a32", Username: "owner"}))
	c := New(newTestLogger(), db)
	c.SetAuth(authenticator.New(newTestLogger(), db))
	cs := &countingCS{}
	c.SetCentralSystem(cs)
	return c, cs
}

// stopPath sends one stop request by one of the two paths.
type stopPath struct {
	name string
	stop func(c *Core, user *entity.User, cp string, conn, tx int) error
}

var stopPaths = []stopPath{
	{"ws StopTransaction", func(c *Core, user *entity.User, cp string, conn, tx int) error {
		return c.WsRequest(user, &entity.UserRequest{
			Token: "tag", Command: entity.StopTransaction,
			ChargePointId: cp, ConnectorId: conn, TransactionId: tx,
		})
	}},
	{"csc RemoteStopTransaction", func(c *Core, user *entity.User, cp string, conn, tx int) error {
		_, err := c.SendCommand(&entity.CentralSystemCommand{
			ChargePointId: cp, ConnectorId: conn,
			FeatureName: "RemoteStopTransaction", Payload: strconv.Itoa(tx),
		}, user)
		return err
	}},
}

func TestStopAccessByRole(t *testing.T) {
	allowed := map[string]bool{"owner": true, "other user": false, "operator": true, "admin": true}
	for _, path := range stopPaths {
		for _, tx := range []int{stopTx, stopTagTx} {
			for name, user := range stopUsers {
				t.Run(fmt.Sprintf("%s/tx%d/%s", path.name, tx, name), func(t *testing.T) {
					c, cs := newStopCore(t)
					err := path.stop(c, user, stopCp, stopConn, tx)
					if allowed[name] {
						require.NoError(t, err)
						require.Equal(t, 1, cs.count())
						cmd := cs.commands[0]
						assert.Equal(t, "RemoteStopTransaction", cmd.FeatureName)
						assert.Equal(t, strconv.Itoa(tx), cmd.Payload)
						assert.Equal(t, stopCp, cmd.ChargePointId)
						return
					}
					require.Error(t, err)
					assert.True(t, errors.Is(err, ErrStopDenied), "got %v", err)
					assert.Contains(t, err.Error(), "not your session")
					assert.Zero(t, cs.count(), "the command must not reach the central system")
				})
			}
		}
	}
}

// The owner's request is checked against the session itself; staff skip the
// check (owner's decision on P-233), so a session closed in the database but
// still charging on the station can be stopped by them.
func TestStopAccessSessionMismatch(t *testing.T) {
	cases := []struct {
		name   string
		cp     string
		conn   int
		tx     int
		reason string
	}{
		{"another connector of the station", stopCp, 1, stopTx, "is not on"},
		{"another station", "PE00009", stopConn, stopTx, "is not on"},
		{"session of the pair is another one", stopCp, stopConn, stopOtherTx, "is not on"},
		{"finished session", stopCp, stopConn, stopDoneTx, "already finished"},
		{"session does not exist", stopCp, stopConn, stopMissing, "not found"},
		{"no transaction id", stopCp, stopConn, 0, "invalid transaction id"},
	}
	for _, path := range stopPaths {
		for _, tc := range cases {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				c, cs := newStopCore(t)
				err := path.stop(c, stopUsers["owner"], tc.cp, tc.conn, tc.tx)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrStopDenied), "got %v", err)
				assert.Contains(t, err.Error(), tc.reason)
				assert.Zero(t, cs.count())

				for _, staff := range []string{"operator", "admin"} {
					require.NoError(t, path.stop(c, stopUsers[staff], tc.cp, tc.conn, tc.tx), staff)
				}
				assert.Equal(t, 2, cs.count())
			})
		}
	}
}

func TestStopAccessCscPayloadNotANumber(t *testing.T) {
	c, cs := newStopCore(t)
	_, err := c.SendCommand(&entity.CentralSystemCommand{
		ChargePointId: stopCp, ConnectorId: stopConn,
		FeatureName: "RemoteStopTransaction", Payload: "9301; 9302",
	}, stopUsers["owner"])
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrStopDenied))
	assert.Zero(t, cs.count())
}

// /csc RemoteStartTransaction carries the id tag the session is billed to:
// staff only. The WebSocket start always sends the user's own tag.
func TestCscRemoteStartAccess(t *testing.T) {
	allowed := map[string]bool{"owner": false, "other user": false, "operator": true, "admin": true}
	for name, user := range stopUsers {
		for _, payload := range []string{stopOwnerTag, ""} {
			t.Run(fmt.Sprintf("%s/payload=%q", name, payload), func(t *testing.T) {
				c, cs := newStopCore(t)
				_, err := c.SendCommand(&entity.CentralSystemCommand{
					ChargePointId: stopCp, ConnectorId: stopConn,
					FeatureName: "RemoteStartTransaction", Payload: payload,
				}, user)
				if allowed[name] {
					require.NoError(t, err)
					require.Equal(t, 1, cs.count())
					assert.Equal(t, payload, cs.commands[0].Payload)
					return
				}
				require.Error(t, err)
				assert.Contains(t, err.Error(), "access denied")
				assert.Zero(t, cs.count())
			})
		}
	}
}
