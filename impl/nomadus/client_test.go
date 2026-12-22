package nomadus

import (
	"context"
	"evsys-back/entity"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	token = "svc-token"
	good  = `{"tariffs":[{"id":"1","currency":"EUR","elements":[{"price_components":[{"type":"ENERGY","price":0.405,"step_size":1}]}],"last_updated":"2026-12-14T22:07:21Z"}]}`
	zero  = `{"tariffs":[{"id":"1","currency":"EUR","elements":[{"price_components":[{"type":"ENERGY","price":0,"step_size":1}]}]}]}`
)

type fakeNomadus struct {
	hits   atomic.Int32
	status atomic.Int32
	body   atomic.Value
	delay  time.Duration
}

func (f *fakeNomadus) answer(status int, body string) {
	f.status.Store(int32(status))
	f.body.Store(body)
}

func (f *fakeNomadus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	time.Sleep(f.delay)
	if r.URL.Path != "/svc/v1/tariffs" || r.Header.Get("Authorization") != "Bearer "+token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(int(f.status.Load()))
	_, _ = io.WriteString(w, f.body.Load().(string))
}

// newClient returns a client on a clock the test moves.
func newClient(t *testing.T, f *fakeNomadus, conf Config) (*Client, *time.Time) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	conf.Url = srv.URL + "/"
	if conf.Token == "" {
		conf.Token = token
	}
	c, err := New(conf, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	return c, &now
}

func TestNewValidates(t *testing.T) {
	for _, conf := range []Config{{Token: "x"}, {Url: "http://x"}, {Url: "not a url", Token: "x"}} {
		_, err := New(conf, slog.Default())
		assert.Error(t, err, "%+v", conf)
	}
}

func TestTariffsCached(t *testing.T) {
	f := &fakeNomadus{}
	f.answer(200, good)
	c, now := newClient(t, f, Config{})

	updated := time.Date(2026, 12, 14, 22, 7, 21, 0, time.UTC)
	want := []entity.RoamingTariff{{Id: "1", Currency: "EUR", PricePerKwh: 0.405, LastUpdated: &updated}}
	for range 3 {
		got, err := c.Tariffs(context.Background())
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.EqualValues(t, 1, f.hits.Load())

	*now = now.Add(tariffsTTL)
	_, err := c.Tariffs(context.Background())
	require.NoError(t, err)
	assert.EqualValues(t, 2, f.hits.Load())
}

func TestTariffsOneRequestAtATime(t *testing.T) {
	for _, status := range []int{200, 500} {
		f := &fakeNomadus{delay: 50 * time.Millisecond}
		f.answer(status, good)
		c, _ := newClient(t, f, Config{})
		var wg sync.WaitGroup
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = c.Tariffs(context.Background())
			}()
		}
		wg.Wait()
		assert.EqualValues(t, 1, f.hits.Load(), "status %d", status)
	}
}

// Whatever Nomadus answers instead of a price, the last good one stays, and
// without one there is an error.
func TestTariffsFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"server error", 500, `{"error":"tariffs not available"}`},
		{"refused", 401, ""},
		{"unreadable", 200, "<html>"},
		{"empty list", 200, `{"tariffs":[]}`},
		{"no list", 200, `{}`},
		{"zero price", 200, zero},
		{"no energy component", 200, `{"tariffs":[{"id":"1","currency":"EUR","elements":[{"price_components":[{"type":"CONGESTION_TIME","price":2}]}]}]}`},
		{"no currency", 200, `{"tariffs":[{"id":"1","elements":[{"price_components":[{"type":"ENERGY","price":0.4}]}]}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeNomadus{}
			f.answer(tt.status, tt.body)
			c, now := newClient(t, f, Config{})

			got, err := c.Tariffs(context.Background())
			require.ErrorIs(t, err, entity.ErrRoamingUnavailable)
			assert.Nil(t, got)

			// no new request during the rest, then a recovery
			f.answer(200, good)
			_, err = c.Tariffs(context.Background())
			require.ErrorIs(t, err, entity.ErrRoamingUnavailable)
			assert.EqualValues(t, 1, f.hits.Load())
			*now = now.Add(retryGap)
			_, err = c.Tariffs(context.Background())
			require.NoError(t, err)

			// a failure after a good answer
			f.answer(tt.status, tt.body)
			*now = now.Add(tariffsTTL)
			got, err = c.Tariffs(context.Background())
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, 0.405, got[0].PricePerKwh)
			assert.EqualValues(t, 3, f.hits.Load())
		})
	}
}

func TestTariffsTimeoutAndWrongToken(t *testing.T) {
	slow := &fakeNomadus{delay: 300 * time.Millisecond}
	slow.answer(200, good)
	c, _ := newClient(t, slow, Config{Timeout: 50 * time.Millisecond})
	_, err := c.Tariffs(context.Background())
	assert.ErrorIs(t, err, entity.ErrRoamingUnavailable)

	f := &fakeNomadus{}
	f.answer(200, good)
	c, _ = newClient(t, f, Config{Token: "other"})
	_, err = c.Tariffs(context.Background())
	assert.ErrorIs(t, err, entity.ErrRoamingUnavailable)
}

// A guest who closes the page must not leave a failure behind for the others.
func TestTariffsCallerGone(t *testing.T) {
	f := &fakeNomadus{}
	f.answer(200, good)
	c, _ := newClient(t, f, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := c.Tariffs(ctx)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}
