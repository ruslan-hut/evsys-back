package http

import (
	"evsys-back/config"
	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	databasemock "evsys-back/impl/database-mock"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLogRoutesStaffOnly: the evsys logs carry RFID tags in clear and the
// payment log, so /log/{name} answers admins and operators only (P-232).
func TestLogRoutesStaffOnly(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := databasemock.NewMockDB()
	db.SeedUser(&entity.User{Username: "boss", Role: "admin", AccessLevel: 10, Token: adminApiToken})
	db.SeedUser(&entity.User{Username: "ops", Role: "operator", AccessLevel: 10, Token: operatorApiToken})
	db.SeedUser(&entity.User{Username: "driver", Role: "user", AccessLevel: 1, Token: userApiToken})
	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)

	callers := []struct {
		who, token string
		status     int
	}{
		{"anonymous", "", http.StatusUnauthorized},
		{"user", userApiToken, http.StatusForbidden},
		{"operator", operatorApiToken, http.StatusOK},
		{"admin", adminApiToken, http.StatusOK},
	}
	for _, name := range []string{"sys", "back", "pay", "errors"} {
		for _, c := range callers {
			t.Run(name+"/"+c.who, func(t *testing.T) {
				resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/log/"+name+"?from=2026-12-01", c.token, "", "")
				require.Equal(t, c.status, resp.StatusCode, string(body))
			})
		}
	}
}
