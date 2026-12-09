package gok

import (
	"context"
	"errors"
	"evsys-back/entity"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const token = "svc-token"

type fakeGok struct {
	hits   atomic.Int32
	status int
	body   string
	delay  time.Duration

	mu   sync.Mutex
	last *http.Request
}

func (f *fakeGok) lastRequest() *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *fakeGok) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	f.mu.Lock()
	f.last = r
	f.mu.Unlock()
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if r.Header.Get("Authorization") != "Token "+token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(f.body))
}

func newClient(t *testing.T, f *fakeGok, timeout time.Duration) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(Config{Url: srv.URL + "/", Token: token, Timeout: timeout})
	require.NoError(t, err)
	return c, srv
}

func TestNewValidates(t *testing.T) {
	for _, conf := range []Config{{Token: "x"}, {Url: "http://x"}, {Url: "not a url", Token: "x"}} {
		_, err := New(conf)
		assert.Error(t, err, "%+v", conf)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name        string
		fake        *fakeGok
		token       string
		unavailable bool
		notFound    bool
		query       bool
		contains    string
	}{
		{name: "server error", fake: &fakeGok{status: 500, body: "boom"}, unavailable: true, contains: "500"},
		{name: "bad gateway", fake: &fakeGok{status: 502}, unavailable: true},
		{name: "wrong token", fake: &fakeGok{}, token: "other", unavailable: true, contains: "401"},
		{name: "unknown site", fake: &fakeGok{status: 404, body: "unknown site"}, notFound: true},
		{name: "bad request", fake: &fakeGok{status: 400, body: `{"error":"to must be after from"}`}, query: true, contains: "to must be after from"},
		{name: "unreadable", fake: &fakeGok{body: "<html>"}, unavailable: true, contains: "unreadable"},
		{name: "timeout", fake: &fakeGok{delay: 300 * time.Millisecond, body: `{}`}, unavailable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newClient(t, tt.fake, 100*time.Millisecond)
			if tt.token != "" {
				c.token = tt.token
			}
			_, err := c.Now(context.Background(), "agent-1")
			require.Error(t, err)
			assert.Equal(t, tt.unavailable, errors.Is(err, entity.ErrEnergyUnavailable), err.Error())
			assert.Equal(t, tt.notFound, errors.Is(err, entity.ErrNotFound), err.Error())
			assert.Equal(t, tt.query, errors.Is(err, entity.ErrEnergyQuery), err.Error())
			if tt.contains != "" {
				assert.Contains(t, err.Error(), tt.contains)
			}
		})
	}
}

func TestServiceAPIOff(t *testing.T) {
	c, _ := newClient(t, &fakeGok{status: 404}, time.Second)
	_, err := c.Sites(context.Background())
	assert.ErrorIs(t, err, entity.ErrEnergyUnavailable, "404 on the list is the API switched off, not an unknown site")
	assert.NotErrorIs(t, err, entity.ErrNotFound)
}

func TestHeavyCallsGetLongerTimeout(t *testing.T) {
	f := &fakeGok{delay: 150 * time.Millisecond, body: `{}`}
	c, _ := newClient(t, f, 50*time.Millisecond)
	_, err := c.Now(context.Background(), "a1")
	assert.ErrorIs(t, err, entity.ErrEnergyUnavailable)
	_, err = c.Energy(context.Background(), "a1", time.Now().Add(-time.Hour), time.Now())
	assert.NoError(t, err)
}

func TestUnreachable(t *testing.T) {
	c, srv := newClient(t, &fakeGok{}, time.Second)
	srv.Close()
	_, err := c.Sites(context.Background())
	assert.ErrorIs(t, err, entity.ErrEnergyUnavailable)
}

func TestSitesCached(t *testing.T) {
	f := &fakeGok{body: `{"sites":[{"agent_id":"a1","name":"ELP","timezone":"Europe/Madrid","evsys_location_ids":["LOC1"],
		"batteries":[{"name":"ess","driver":"huawei","enabled":true,"capacity_kwh":430}]}]}`}
	c, _ := newClient(t, f, time.Second)
	clock := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return clock }

	sites, err := c.Sites(context.Background())
	require.NoError(t, err)
	require.Len(t, sites, 1)
	assert.Equal(t, "ELP", sites[0].Name)
	assert.Equal(t, []string{"LOC1"}, sites[0].EVSysLocationIds)
	assert.Equal(t, 430.0, *sites[0].Batteries[0].CapacityKWh)
	assert.Equal(t, "/api/svc/v1/sites", f.lastRequest().URL.Path)

	_, _ = c.Sites(context.Background())
	assert.EqualValues(t, 1, f.hits.Load(), "cached")
	clock = clock.Add(sitesTTL + time.Second)
	_, _ = c.Sites(context.Background())
	assert.EqualValues(t, 2, f.hits.Load(), "expired")
}

func TestNowCachedPerAgentErrorsNot(t *testing.T) {
	f := &fakeGok{body: `{"agent_id":"a1","online":true,"site":{"soc":55,"pv_w":8000,"fresh":true},"batteries":[{"battery":"ess","soc":55,"battery_w":-3000,"pv_w":null,"fresh":true}]}`}
	c, _ := newClient(t, f, time.Second)
	clock := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return clock }

	now, err := c.Now(context.Background(), "a1")
	require.NoError(t, err)
	assert.Equal(t, 55.0, *now.Site.Soc)
	assert.Nil(t, now.Batteries[0].PvW, "null stays null, not zero")
	assert.Equal(t, -3000.0, *now.Batteries[0].BatteryW)

	_, _ = c.Now(context.Background(), "a1")
	assert.EqualValues(t, 1, f.hits.Load())
	_, _ = c.Now(context.Background(), "a2")
	assert.EqualValues(t, 2, f.hits.Load(), "another agent")
	clock = clock.Add(nowTTL + time.Second)
	_, _ = c.Now(context.Background(), "a1")
	assert.EqualValues(t, 3, f.hits.Load(), "expired")

	f.status = 500
	clock = clock.Add(nowTTL + time.Second)
	_, err = c.Now(context.Background(), "a1")
	require.Error(t, err)
	f.status = 0
	_, err = c.Now(context.Background(), "a1")
	require.NoError(t, err)
	assert.EqualValues(t, 5, f.hits.Load(), "a failure is not cached")
}

func TestRangeQueries(t *testing.T) {
	f := &fakeGok{body: `{}`}
	c, _ := newClient(t, f, time.Second)
	madrid, _ := time.LoadLocation("Europe/Madrid")
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, madrid)
	to := time.Date(2026, 12, 9, 0, 0, 0, 0, madrid)

	tests := []struct {
		name, path string
		call       func() error
		extra      map[string]string
	}{
		{"series", "/api/svc/v1/sites/a%201/series", func() error { _, err := c.Series(context.Background(), "a 1", from, to, "15m"); return err }, map[string]string{"bucket": "15m"}},
		{"energy", "/api/svc/v1/sites/a%201/energy", func() error { _, err := c.Energy(context.Background(), "a 1", from, to); return err }, nil},
		{"sessions", "/api/svc/v1/sites/a%201/sessions", func() error { _, err := c.Sessions(context.Background(), "a 1", from, to, 50, 100); return err }, map[string]string{"limit": "50", "offset": "100"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.call())
			assert.Equal(t, tt.path, f.lastRequest().URL.EscapedPath())
			q := f.lastRequest().URL.Query()
			assert.Equal(t, "2026-12-07T23:00:00Z", q.Get("from"))
			assert.Equal(t, "2026-12-08T23:00:00Z", q.Get("to"))
			for k, v := range tt.extra {
				assert.Equal(t, v, q.Get(k))
			}
		})
	}
}
