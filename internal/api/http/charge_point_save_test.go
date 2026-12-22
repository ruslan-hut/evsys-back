package http

import (
	"context"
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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChargePointSaveAdminOnly: the access level alone let any signed-in user
// edit the stations of their level (P-283).
func TestChargePointSaveAdminOnly(t *testing.T) {
	const body = `{"charge_point_id":"CP1","title":"New"}`
	for _, tt := range []struct {
		name, path, token, body string
		status                  int
	}{
		{"admin", "CP1", adminApiToken, body, http.StatusOK},
		{"operator", "CP1", operatorApiToken, body, http.StatusForbidden},
		{"user", "CP1", userApiToken, body, http.StatusForbidden},
		{"anonymous", "CP1", "", body, http.StatusUnauthorized},
		{"other station in the path", "CP2", adminApiToken, body, http.StatusBadRequest},
		{"no id in the body", "CP1", adminApiToken, `{"title":"New"}`, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			db := databasemock.NewMockDB()
			db.SeedUser(&entity.User{Username: "boss", Role: "admin", AccessLevel: 10, Token: adminApiToken})
			db.SeedUser(&entity.User{Username: "ops", Role: "operator", AccessLevel: 10, Token: operatorApiToken})
			db.SeedUser(&entity.User{Username: "driver", AccessLevel: 10, Token: userApiToken})
			db.SeedChargePoint(&entity.ChargePoint{Id: "CP1", Title: "Old"})
			db.SeedChargePoint(&entity.ChargePoint{Id: "CP2", Title: "Old"})
			c := core.New(log, db)
			c.SetAuth(authenticator.New(log, db))
			srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
			defer srv.Close()

			resp, answer := do(t, http.MethodPost, srv.URL+"/api/v1/point/"+tt.path, tt.token, "application/json", tt.body)
			assert.Equal(t, tt.status, resp.StatusCode, string(answer))

			want := map[string]string{"CP1": "Old", "CP2": "Old"}
			if tt.status == http.StatusOK {
				want["CP1"] = "New"
			}
			for id, title := range want {
				cp, err := db.GetChargePoint(context.Background(), 10, id)
				require.NoError(t, err)
				assert.Equal(t, title, cp.Title, id)
			}

			// reading stays open to every signed-in user
			for _, path := range []string{"/api/v1/point/CP1", "/api/v1/chp"} {
				resp, _ = do(t, http.MethodGet, srv.URL+path, userApiToken, "", "")
				assert.Equal(t, http.StatusOK, resp.StatusCode, path)
			}
		})
	}
}
