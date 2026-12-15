package centralsystem

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	database_mock "evsys-back/impl/database-mock"
	"evsys-back/internal/lib/api/cont"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingCS struct{ calls int }

func (f *countingCS) SendCommand(*entity.CentralSystemCommand) *entity.CentralSystemResponse {
	f.calls++
	return &entity.CentralSystemResponse{Status: entity.Success, Info: `{"status":"Accepted"}`}
}

// P-233: a refused /csc command answers like every other refused command on
// this endpoint - 400 with the usual error body - and never reaches the
// central system.
func TestCommandRefusalShape(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := database_mock.NewMockDB()
	owner := &entity.UserTag{UserId: "user-owner", IdTag: "TAG1"}
	db.SeedTransaction(&entity.Transaction{TransactionId: 9501, ChargePointId: "PE1", ConnectorId: 1, IdTag: "TAG1", UserTag: owner})
	cr := core.New(logger, db)
	cr.SetAuth(authenticator.New(logger, db))
	cs := &countingCS{}
	cr.SetCentralSystem(cs)
	handler := Command(logger, cr)

	post := func(user *entity.User, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/csc", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(cont.PutUser(r.Context(), user))
		w := httptest.NewRecorder()
		handler(w, r)
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return w, out
	}
	stranger := &entity.User{UserId: "user-stranger", Username: "stranger", Role: "user"}
	ownerUser := &entity.User{UserId: "user-owner", Username: "owner", Role: "user"}

	cases := []struct {
		name string
		user *entity.User
		body map[string]any
	}{
		{"stop of another user's session", stranger, map[string]any{"charge_point_id": "PE1", "connector_id": 1, "feature_name": "RemoteStopTransaction", "payload": "9501"}},
		{"start on someone's tag", stranger, map[string]any{"charge_point_id": "PE1", "connector_id": 1, "feature_name": "RemoteStartTransaction", "payload": "TAG1"}},
		// the shape the refusals above must match: an admin command
		{"admin command, for reference", stranger, map[string]any{"charge_point_id": "PE1", "feature_name": "ChangeConfiguration", "payload": "{}"}},
	}
	var reference map[string]any
	for i := len(cases) - 1; i >= 0; i-- {
		tc := cases[i]
		w, out := post(tc.user, tc.body)
		assert.Equal(t, http.StatusBadRequest, w.Code, tc.name)
		assert.Contains(t, out["status_message"], "Failed to send command: ", tc.name)
		if reference == nil {
			reference = out
		}
		assert.Equal(t, reference["status_code"], out["status_code"], tc.name)
	}
	assert.Zero(t, cs.calls)

	w, _ := post(ownerUser, cases[0].body)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 1, cs.calls)
}
