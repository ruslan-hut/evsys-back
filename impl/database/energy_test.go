package database

import (
	"context"
	"evsys-back/entity"
	"evsys-back/impl/core"
	"evsys-back/impl/gok"
	"evsys-back/impl/reports"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// The charging side of the site energy against MongoDB: the load
// aggregation, cut at the edges of a local day of the site and put into the
// intervals gok-cs answers with.

type allowEnergy struct{ core.Authenticator }

func (allowEnergy) HasAccess(*entity.User, string) error { return nil }

// gokDay answers gok-cs for one site serving location ELP: hourly or
// quarter-hourly points of the local day 2026-12-08 (UTC+1), the grid
// supplying everything.
func gokDay(t *testing.T) *gok.Client {
	t.Helper()
	start := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/svc/v1/")
		switch {
		case path == "sites":
			fmt.Fprint(w, `{"sites":[{"agent_id":"elp","name":"ELP","timezone":"Europe/Madrid","evsys_location_ids":["ELP"]}]}`)
		case strings.HasSuffix(path, "/energy"):
			fmt.Fprint(w, `{"site":{"pv_kwh":0,"coverage":1},"batteries":[]}`)
		case strings.HasSuffix(path, "/series"):
			step := time.Hour
			if r.URL.Query().Get("bucket") == "15m" {
				step = 15 * time.Minute
			}
			var pts []string
			for at := start; at.Before(start.Add(24 * time.Hour)); at = at.Add(step) {
				pts = append(pts, fmt.Sprintf(`{"start":%q,"end":%q,"pv_w":0,"battery_w":0,"grid_import_w":20000,"coverage":1}`,
					at.Format(time.RFC3339), at.Add(step).Format(time.RFC3339)))
			}
			fmt.Fprintf(w, `{"bucket":%q,"site":[%s],"batteries":[]}`, r.URL.Query().Get("bucket"), strings.Join(pts, ","))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client, err := gok.New(gok.Config{Url: srv.URL, Token: "t", Timeout: time.Second})
	require.NoError(t, err)
	return client
}

// minutes of 7 kW samples from a UTC start, one per minute.
func samples(from time.Time, count, watts int) []bson.M {
	out := make([]bson.M, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, bson.M{"power_rate": watts, "time": from.Add(time.Duration(i) * time.Minute)})
	}
	return out
}

func session(id int, cp string, start time.Time, minutes int) bson.M {
	return bson.M{
		"transaction_id": id, "charge_point_id": cp, "is_finished": true,
		"time_start": start, "time_stop": start.Add(time.Duration(minutes) * time.Minute),
		"meter_start": 0, "meter_stop": minutes * 7000 / 60,
		"meter_values": samples(start, minutes, 7000),
	}
}

func TestSiteEnergyChargersMongo(t *testing.T) {
	m := testMongo(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	seed(t, m, collectionChargePoints,
		bson.M{"charge_point_id": "CP1", "location_id": "ELP"},
		bson.M{"charge_point_id": "CP2", "location_id": "ELP"},
		bson.M{"charge_point_id": "OTHER", "location_id": "OFFICE"},
	)
	localMidnight := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	nextMidnight := localMidnight.Add(24 * time.Hour)
	seed(t, m, collectionTransactions,
		// half of it before the local day: 30 min inside
		session(1, "CP1", localMidnight.Add(-30*time.Minute), 60),
		// 10 min before the next midnight, 10 after
		session(2, "CP2", nextMidnight.Add(-10*time.Minute), 20),
		// another location
		session(3, "OTHER", localMidnight.Add(2*time.Hour), 60),
	)

	c := core.New(log, m)
	c.SetAuth(allowEnergy{})
	c.SetReports(reports.New(m, log))
	c.SetGok(gokDay(t))
	admin := &entity.User{Username: "boss", Role: "admin", AccessLevel: 10}
	ctx := context.Background()
	q := &entity.EnergyQuery{LocationId: "ELP", From: "2026-12-08", To: "2026-12-08"}

	inside := 30*7000.0/60 + 10*7000.0/60 // Wh within the local day

	summary, err := c.EnergySummary(ctx, admin, q, true)
	require.NoError(t, err)
	require.NotNil(t, summary.Chargers)
	assert.InDelta(t, inside, summary.Chargers.EnergyWh, 0.1)
	assert.Equal(t, 1, summary.Chargers.Sessions, "only session 1 finished in the day")
	assert.Equal(t, 30*7000/60*2, summary.Chargers.SessionsEnergyWh)
	require.NotNil(t, summary.Balance)
	assert.InDelta(t, inside, summary.Balance.FromGridWh, 0.1)
	assert.Equal(t, 0.0, summary.Balance.UnattributedWh)

	q.Bucket = "1h"
	series, err := c.EnergySeries(ctx, admin, q)
	require.NoError(t, err)
	require.Len(t, series.Points, 24)
	assert.InDelta(t, 3500, *series.Points[0].ChargersWh, 0.1, "00:00-01:00 local")
	assert.InDelta(t, 3500, *series.Points[0].ChargersW, 0.1)
	assert.InDelta(t, 10*7000.0/60, *series.Points[23].ChargersWh, 0.1, "23:00-24:00 local")
	total := 0.0
	for _, p := range series.Points {
		total += *p.ChargersWh
	}
	assert.InDelta(t, inside, total, 0.2, "the series adds up to the summary")
}
