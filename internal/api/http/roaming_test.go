package http

import (
	"evsys-back/config"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	databasemock "evsys-back/impl/database-mock"
	"evsys-back/impl/nomadus"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRoamingTestServer reads tariffs from a Nomadus answering status and
// body; status 0 leaves Nomadus unconfigured.
func newRoamingTestServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := databasemock.NewMockDB()
	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	if status != 0 {
		n := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(n.Close)
		client, err := nomadus.New(nomadus.Config{Url: n.URL, Token: "svc"}, log)
		require.NoError(t, err)
		c.SetNomadus(client)
	}
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestRoamingTariffsForGuest(t *testing.T) {
	srv := newRoamingTestServer(t, 200, `{"tariffs":[{"id":"1","currency":"EUR","elements":[{"price_components":[{"type":"ENERGY","price":0.405,"step_size":1}]}],"last_updated":"2026-12-14T22:07:21Z"}]}`)
	resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/roaming/tariffs", "", "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	// the whole answer: a field added by accident would be public
	assert.JSONEq(t, `[{"id":"1","currency":"EUR","price_per_kwh":0.405,"last_updated":"2026-12-14T22:07:21Z"}]`, string(body))
}

func TestRoamingTariffsUnavailable(t *testing.T) {
	srv := newRoamingTestServer(t, 200, `{"tariffs":[]}`)
	resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/roaming/tariffs", "", "", "")
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.NotContains(t, string(body), "nomadus")

	srv = newRoamingTestServer(t, 0, "")
	resp, _ = do(t, http.MethodGet, srv.URL+"/api/v1/roaming/tariffs", "", "", "")
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}
