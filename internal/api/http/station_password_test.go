package http

import (
	"bytes"
	"encoding/json"
	"evsys-back/config"
	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	databasemock "evsys-back/impl/database-mock"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	stationPassword    = "Kz7Kz7Kz7Kz7Kz7Kz7Kz"
	newStationPassword = "Yq7Yq7Yq7Yq7Yq7Yq7Yq"
	passwordPath       = "/api/v1/point/CP1/password"
)

// lockedBuffer collects the log of the server goroutines.
type lockedBuffer struct {
	mux sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mux.Lock()
	defer b.mux.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mux.Lock()
	defer b.mux.Unlock()
	return b.buf.String()
}

func newStationPasswordServer(t *testing.T) (*httptest.Server, *databasemock.MockDB, *lockedBuffer) {
	t.Helper()
	logged := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db := databasemock.NewMockDB()
	db.SeedUser(&entity.User{Username: "boss", Role: "admin", AccessLevel: 10, Token: adminApiToken})
	db.SeedUser(&entity.User{Username: "ops", Role: "operator", AccessLevel: 10, Token: operatorApiToken})
	db.SeedUser(&entity.User{Username: "driver", Role: "user", AccessLevel: 1, Token: userApiToken})
	db.SeedChargePoint(&entity.ChargePoint{Id: "CP1", Title: "Old"})
	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)
	return srv, db, logged
}

func passwordBody(password string) string {
	b, _ := json.Marshal(map[string]string{"password": password})
	return string(b)
}

func TestStationPasswordAccess(t *testing.T) {
	srv, db, _ := newStationPasswordServer(t)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, tt := range []struct {
			who, token string
			status     int
		}{
			{"anonymous", "", http.StatusUnauthorized},
			{"user", userApiToken, http.StatusForbidden},
			{"operator", operatorApiToken, http.StatusForbidden},
		} {
			t.Run(method+"/"+tt.who, func(t *testing.T) {
				resp, body := do(t, method, srv.URL+passwordPath, tt.token, "application/json", passwordBody(stationPassword))
				assert.Equal(t, tt.status, resp.StatusCode, string(body))
			})
		}
	}
	_, stored := db.ChargePointCredentials("CP1")
	assert.False(t, stored, "a refused request stored a password")
}

func TestStationPasswordSetAndReplace(t *testing.T) {
	srv, db, logged := newStationPasswordServer(t)

	resp, body := do(t, http.MethodGet, srv.URL+passwordPath, adminApiToken, "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"charge_point_id":"CP1","is_set":false}`, string(body))

	for _, password := range []string{stationPassword, newStationPassword} {
		resp, put := do(t, http.MethodPut, srv.URL+passwordPath, adminApiToken, "application/json", passwordBody(password))
		require.Equal(t, http.StatusOK, resp.StatusCode, string(put))
		var fields map[string]any
		require.NoError(t, json.Unmarshal(put, &fields))
		assert.Len(t, fields, 3)
		assert.Equal(t, "CP1", fields["charge_point_id"])
		assert.Equal(t, true, fields["is_set"])
		assert.NotEmpty(t, fields["updated_at"])

		_, get := do(t, http.MethodGet, srv.URL+passwordPath, adminApiToken, "", "")
		assert.JSONEq(t, string(put), string(get))

		stored, ok := db.ChargePointCredentials("CP1")
		require.True(t, ok)
		assert.Equal(t, entity.HashStationPassword(password), stored.PasswordHash)
		assert.NotContains(t, logged.String(), password)
		assert.NotContains(t, logged.String(), stored.PasswordHash)
	}
	assert.Contains(t, logged.String(), `msg="station password changed" mod=impl.core user=boss charge_point_id=CP1`)
}

func TestStationPasswordRefused(t *testing.T) {
	const secret = "SecretValueOfTheTest"
	for _, tt := range []struct {
		name, path, body string
		status           int
	}{
		{"short", passwordPath, passwordBody(secret[:15]), http.StatusBadRequest},
		{"long", passwordPath, passwordBody(secret + "x"), http.StatusBadRequest},
		{"hex only", passwordPath, passwordBody("0123456789abcdef"), http.StatusBadRequest},
		{"punctuation", passwordPath, passwordBody("SecretValueOfThe-!"), http.StatusBadRequest},
		{"no password", passwordPath, `{}`, http.StatusBadRequest},
		{"no body", passwordPath, ``, http.StatusBadRequest},
		{"broken json", passwordPath, `{"password":"` + secret, http.StatusBadRequest},
		{"not json", passwordPath, secret, http.StatusBadRequest},
		{"wrong type", passwordPath, `{"password":["` + secret + `"]}`, http.StatusBadRequest},
		{"too large", passwordPath, passwordBody(string(bytes.Repeat([]byte("Secret"), 500))), http.StatusBadRequest},
		{"unknown station", "/api/v1/point/CP9/password", passwordBody(secret), http.StatusNotFound},
		{"id is exact", "/api/v1/point/cp1/password", passwordBody(secret), http.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, db, logged := newStationPasswordServer(t)
			resp, body := do(t, http.MethodPut, srv.URL+tt.path, adminApiToken, "application/json", tt.body)
			assert.Equal(t, tt.status, resp.StatusCode, string(body))
			for _, text := range []string{string(body), logged.String()} {
				assert.NotContains(t, text, "Secret")
				assert.NotContains(t, text, "0123456789abcdef")
				assert.NotContains(t, text, entity.HashStationPassword(secret))
			}
			_, stored := db.ChargePointCredentials("CP1")
			assert.False(t, stored)
		})
	}

	srv, _, _ := newStationPasswordServer(t)
	resp, _ := do(t, http.MethodGet, srv.URL+"/api/v1/point/CP9/password", adminApiToken, "", "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
