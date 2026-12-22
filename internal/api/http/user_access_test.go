package http

import (
	"context"
	"encoding/json"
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
	"golang.org/x/crypto/bcrypt"
)

func userAccessServer(t *testing.T) (*databasemock.MockDB, string) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := databasemock.NewMockDB()
	for _, u := range []*entity.User{
		{Username: "boss", Role: "admin", AccessLevel: 10, Token: adminApiToken},
		{Username: "boss2", Role: "admin", AccessLevel: 1},
		{Username: "ops", Role: "operator", AccessLevel: 5, Token: operatorApiToken},
		{Username: "ops2", Role: "operator", AccessLevel: 1},
		{Username: "driver", AccessLevel: 1, Token: userApiToken},
		{Username: "signedup", Role: "user"},
		{Username: "vip", AccessLevel: 10},
	} {
		u.Name, u.Password, u.PaymentPlan, u.UserId = "Old", "old-hash", "default", "id-"+u.Username
		db.SeedUser(u)
	}
	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)
	return db, srv.URL + "/api/v1/users/"
}

// accounts is the stored state without the time of the last request.
func accounts(t *testing.T, db *databasemock.MockDB) map[string]entity.User {
	list, err := db.GetUsers(context.Background())
	require.NoError(t, err)
	all := make(map[string]entity.User, len(list))
	for _, u := range list {
		stored := *u
		stored.LastSeen = entity.User{}.LastSeen
		all[u.Username] = stored
	}
	return all
}

// TestRegisterIgnoresRights: the body used to be decoded into the whole user,
// so an invite code was enough to sign up as an admin (P-284).
func TestRegisterIgnoresRights(t *testing.T) {
	for name, extra := range map[string]string{
		"plain": ``,
		"rights": `,"role":"admin","access_level":10,"payment_plan":"free","group":"office","user_id":"id-boss",
			"date_registered":"2001-01-01T00:00:00Z","warning_emails_enabled":true,"warning_email":"a@example.com"`,
		"invalid extras are not an error": `,"role":"root","access_level":99,"group":7`,
	} {
		t.Run(name, func(t *testing.T) {
			db, url := userAccessServer(t)
			db.SeedInvite("CODE1")
			resp, body := do(t, http.MethodPost, url+"register", "", "application/json",
				`{"username":"new","password":"secret1","token":"CODE1","name":"New","email":"n@example.com"`+extra+`}`)
			require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

			got, err := db.GetUser(context.Background(), "new")
			require.NoError(t, err)
			assert.Equal(t, "user", got.Role)
			assert.False(t, got.IsPowerUser())
			assert.Zero(t, got.AccessLevel)
			assert.Equal(t, "default", got.PaymentPlan)
			assert.Equal(t, "default", got.Group)
			assert.NotEqual(t, "id-boss", got.UserId)
			assert.Greater(t, got.DateRegistered.Year(), 2001)
			assert.False(t, got.WarningEmailsEnabled)
			assert.Empty(t, got.WarningEmail)
			assert.Equal(t, "New", got.Name)
			assert.Equal(t, "n@example.com", got.Email)
			assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(got.Password), []byte("secret1")))

			// the shape is published: every field stays, the hash is blank
			assert.NotContains(t, string(body), got.Password)
			var answer map[string]any
			require.NoError(t, json.Unmarshal(body, &answer))
			assert.Equal(t, "", answer["password"])
			assert.Equal(t, got.UserId, answer["user_id"])
			for _, field := range []string{"username", "name", "role", "access_level", "email", "payment_plan",
				"group", "token", "date_registered", "last_seen", "warning_emails_enabled", "warning_email"} {
				assert.Contains(t, answer, field)
			}
		})
	}
}

func TestUserWriteRefused(t *testing.T) {
	for _, tt := range []struct{ name, token, method, path, body string }{
		{"raises self to admin", operatorApiToken, "PUT", "update/ops", `{"role":"admin","access_level":5}`},
		{"raises own level", operatorApiToken, "PUT", "update/ops", `{"role":"operator","access_level":10}`},
		{"lowers own level to 0", operatorApiToken, "PUT", "update/ops", `{"role":"operator","access_level":0}`},
		{"makes a user admin", operatorApiToken, "PUT", "update/driver", `{"role":"admin"}`},
		{"makes a user operator", operatorApiToken, "PUT", "update/driver", `{"role":"operator"}`},
		{"raises a user above own level", operatorApiToken, "PUT", "update/driver", `{"access_level":6}`},
		{"password of a user above own level", operatorApiToken, "PUT", "update/vip", `{"password":"secret1"}`},
		{"password of an admin", operatorApiToken, "PUT", "update/boss2", `{"password":"secret1","role":"admin","access_level":1}`},
		{"demotes an admin", operatorApiToken, "PUT", "update/boss2", `{"role":""}`},
		{"password of an operator", operatorApiToken, "PUT", "update/ops2", `{"password":"secret1","role":"operator","access_level":1}`},
		{"creates an admin", operatorApiToken, "POST", "create", `{"username":"new","password":"secret1","role":"admin"}`},
		{"creates an operator", operatorApiToken, "POST", "create", `{"username":"new","password":"secret1","role":"operator"}`},
		{"creates above own level", operatorApiToken, "POST", "create", `{"username":"new","password":"secret1","access_level":6}`},
		{"deletes an admin", operatorApiToken, "DELETE", "delete/boss2", ""},
		{"deletes an operator", operatorApiToken, "DELETE", "delete/ops2", ""},
		{"deletes self", operatorApiToken, "DELETE", "delete/ops", ""},
		{"deletes a user above own level", operatorApiToken, "DELETE", "delete/vip", ""},
		{"user edits self", userApiToken, "PUT", "update/driver", `{"name":"New"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, url := userAccessServer(t)
			before := accounts(t, db)
			resp, body := do(t, tt.method, url+tt.path, tt.token, "application/json", tt.body)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
			assert.Equal(t, before, accounts(t, db))
		})
	}
}

func TestUserWriteAllowed(t *testing.T) {
	for _, tt := range []struct {
		name, token, method, path, body string
		status                          int
		username                        string
		role                            string
		level                           int
	}{
		{"operator edits a user", operatorApiToken, "PUT", "update/driver", `{"name":"New","password":"secret1","access_level":5}`, 200, "driver", "", 5},
		{"operator edits a user who signed up", operatorApiToken, "PUT", "update/signedup", `{"name":"New"}`, 200, "signedup", "", 0},
		{"operator renames self", operatorApiToken, "PUT", "update/ops", `{"name":"New"}`, 200, "ops", "operator", 5},
		{"operator renames self, empty role", operatorApiToken, "PUT", "update/ops", `{"name":"New","role":"","access_level":5}`, 200, "ops", "operator", 5},
		{"operator renames self, as the form sends it", operatorApiToken, "PUT", "update/ops", `{"name":"New","role":"operator","access_level":5}`, 200, "ops", "operator", 5},
		{"operator creates a user", operatorApiToken, "POST", "create", `{"username":"new","name":"New","password":"secret1","access_level":5}`, 201, "new", "", 5},
		{"operator deletes a user", operatorApiToken, "DELETE", "delete/driver", "", 200, "driver", "", 0},
		{"admin makes an admin", adminApiToken, "PUT", "update/driver", `{"name":"New","role":"admin","access_level":10}`, 200, "driver", "admin", 10},
		{"admin demotes an admin", adminApiToken, "PUT", "update/boss2", `{"name":"New"}`, 200, "boss2", "", 0},
		{"admin creates an operator", adminApiToken, "POST", "create", `{"username":"new","name":"New","password":"secret1","role":"operator","access_level":10}`, 201, "new", "operator", 10},
		{"admin deletes an admin", adminApiToken, "DELETE", "delete/boss2", "", 200, "boss2", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, url := userAccessServer(t)
			before := accounts(t, db)
			resp, body := do(t, tt.method, url+tt.path, tt.token, "application/json", tt.body)
			require.Equal(t, tt.status, resp.StatusCode, string(body))

			after := accounts(t, db)
			got, found := after[tt.username]
			if tt.method == "DELETE" {
				assert.False(t, found)
			} else {
				require.True(t, found)
				assert.Equal(t, "New", got.Name)
				assert.Equal(t, tt.role, got.Role)
				assert.Equal(t, tt.level, got.AccessLevel)
				assert.NotContains(t, string(body), got.Password)
			}
			// nobody else is touched
			delete(before, tt.username)
			delete(after, tt.username)
			assert.Equal(t, before, after)
		})
	}
}

func TestCreateExistingUserStays400(t *testing.T) {
	_, url := userAccessServer(t)
	resp, body := do(t, http.MethodPost, url+"create", adminApiToken, "application/json",
		`{"username":"driver","password":"secret1"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))
}
