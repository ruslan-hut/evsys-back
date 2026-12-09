package http

import (
	"evsys-back/config"
	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	databasemock "evsys-back/impl/database-mock"
	"evsys-back/impl/gok"
	"evsys-back/impl/reports"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gokServiceToken = "gok-service-token"

// fakeGokCs answers the gok-cs service API with one site serving location
// ELP and one serving none.
type fakeGokCs struct {
	failing atomic.Bool
}

func (f *fakeGokCs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Token "+gokServiceToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if f.failing.Load() {
		http.Error(w, "database locked", http.StatusInternalServerError)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/svc/v1/")
	switch {
	case path == "sites":
		_, _ = io.WriteString(w, `{"sites":[
			{"agent_id":"elp-agent","name":"ELP","timezone":"Europe/Madrid","online":true,"evsys_location_ids":["ELP"],"batteries":[{"name":"ess","driver":"huawei","enabled":true,"capacity_kwh":430}]},
			{"agent_id":"merce-agent","name":"Merce 5","timezone":"Europe/Madrid","online":true,"evsys_location_ids":[],"batteries":[]}]}`)
	case strings.HasSuffix(path, "/now"):
		_, _ = io.WriteString(w, `{"agent_id":"elp-agent","online":true,"server_time":"2026-12-09T15:00:00+01:00",
			"site":{"soc":55,"battery_w":5000,"pv_w":8000,"grid_import_w":2000,"load_w":15000,"fresh":true},
			"batteries":[{"battery":"ess","soc":55,"battery_w":5000,"pv_w":8000,"grid_import_w":2000,"load_w":15000,"measured_at":"2026-12-09T14:59:55+01:00","fresh":true}],"alarms":[]}`)
	case strings.HasSuffix(path, "/energy"):
		_, _ = io.WriteString(w, `{"site":{"pv_kwh":210.4,"load_kwh":512.9,"import_kwh":340.2,"export_kwh":0,"charge_kwh":180,"discharge_kwh":171.3,"grid_charge_kwh":120.5,"minutes":1440,"expected_minutes":1440,"coverage":1},"batteries":[]}`)
	case strings.HasSuffix(path, "/series"):
		_, _ = io.WriteString(w, `{"bucket":"`+r.URL.Query().Get("bucket")+`","site":[{"start":"2026-12-08T00:00:00+01:00","end":"2026-12-08T01:00:00+01:00","pv_w":0,"load_w":2000,"battery_w":-3000,"grid_import_w":5000,"soc_end":40,"coverage":1}],"batteries":[]}`)
	case strings.HasSuffix(path, "/sessions"):
		_, _ = io.WriteString(w, `{"summaries":[],"sessions":[{"id":7,"battery_name":"ess","type":"charge","started_at":"2026-12-08T02:00:00+01:00","energy_wh":20000,"cost_eur":-1.5}],"total":1,"limit":100,"offset":0}`)
	default:
		http.Error(w, "unknown site", http.StatusNotFound)
	}
}

func newEnergyTestServer(t *testing.T, withGok bool) (*httptest.Server, *fakeGokCs) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := databasemock.NewMockDB()
	db.SeedUser(&entity.User{Username: "boss", Role: "admin", AccessLevel: 10, Token: adminApiToken})
	db.SeedUser(&entity.User{Username: "ops", Role: "operator", AccessLevel: 10, Token: operatorApiToken})
	db.SeedUser(&entity.User{Username: "driver", Role: "user", AccessLevel: 1, Token: userApiToken})

	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	c.SetReports(reports.New(db, log))

	fake := &fakeGokCs{}
	if withGok {
		gokSrv := httptest.NewServer(fake)
		t.Cleanup(gokSrv.Close)
		client, err := gok.New(gok.Config{Url: gokSrv.URL, Token: gokServiceToken, Timeout: time.Second})
		require.NoError(t, err)
		c.SetGok(client)
	}
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)
	return srv, fake
}

func TestEnergyRoutes(t *testing.T) {
	srv, _ := newEnergyTestServer(t, true)
	tests := []struct {
		name, path, token string
		status            int
		check             func(t *testing.T, body map[string]any)
	}{
		{"anonymous", "/api/v1/energy/sites", "", http.StatusUnauthorized, nil},
		{"user", "/api/v1/energy/sites", userApiToken, http.StatusForbidden, nil},
		{"operator lists sites", "/api/v1/energy/sites", operatorApiToken, http.StatusOK, nil},
		{"now by location", "/api/v1/energy/ELP/now", operatorApiToken, http.StatusOK, func(t *testing.T, b map[string]any) {
			assert.EqualValues(t, 15000, b["load_w"])
			assert.Equal(t, "2026-12-09T13:59:55Z", b["measured_at"])
			assert.NotNil(t, b["chargers"])
		}},
		{"now by site name", "/api/v1/energy/Merce%205/now", adminApiToken, http.StatusOK, func(t *testing.T, b map[string]any) {
			assert.Nil(t, b["chargers"])
		}},
		{"series", "/api/v1/energy/ELP/series?from=2026-12-08&to=2026-12-08&bucket=1h", adminApiToken, http.StatusOK, func(t *testing.T, b map[string]any) {
			pts := b["points"].([]any)
			require.Len(t, pts, 1)
			p := pts[0].(map[string]any)
			assert.Equal(t, "2026-12-07T23:00:00Z", p["start"])
			assert.EqualValues(t, 0, p["chargers_wh"])
		}},
		{"summary", "/api/v1/energy/ELP/summary?from=2026-12-08", adminApiToken, http.StatusOK, func(t *testing.T, b map[string]any) {
			assert.EqualValues(t, 210400, b["totals"].(map[string]any)["pv_wh"])
			assert.NotNil(t, b["balance"])
			assert.NotNil(t, b["chargers"])
		}},
		{"sessions", "/api/v1/energy/merce-agent/sessions?from=2026-12-08&limit=10", adminApiToken, http.StatusOK, func(t *testing.T, b map[string]any) {
			assert.EqualValues(t, -150, b["sessions"].([]any)[0].(map[string]any)["cost_cents"])
			assert.EqualValues(t, 10, b["limit"])
		}},
		{"bad limit", "/api/v1/energy/ELP/sessions?limit=x", adminApiToken, http.StatusBadRequest, nil},
		{"bad bucket", "/api/v1/energy/ELP/series?bucket=5m", adminApiToken, http.StatusBadRequest, nil},
		{"bad date", "/api/v1/energy/ELP/summary?from=yesterday", adminApiToken, http.StatusBadRequest, nil},
		{"unknown site", "/api/v1/energy/nowhere/now", adminApiToken, http.StatusNotFound, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := do(t, http.MethodGet, srv.URL+tt.path, tt.token, "", "")
			require.Equal(t, tt.status, resp.StatusCode, string(body))
			if tt.check != nil {
				tt.check(t, decode(t, body))
			}
		})
	}
}

func TestEnergyRoutesWhenGokFails(t *testing.T) {
	srv, fake := newEnergyTestServer(t, true)
	fake.failing.Store(true)
	resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/energy/sites", adminApiToken, "", "")
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Contains(t, string(body), "unavailable")

	srv, _ = newEnergyTestServer(t, false)
	resp, _ = do(t, http.MethodGet, srv.URL+"/api/v1/energy/sites", adminApiToken, "", "")
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}
