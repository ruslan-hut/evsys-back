package mcpserver

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEnergy holds the canned energy answers; err, when set, is returned by
// every energy call.
type fakeEnergy struct {
	sites    []*entity.EnergySite
	now      *entity.EnergyNow
	series   *entity.EnergySeries
	summary  *entity.EnergySummary
	sessions *entity.BatterySessions
	err      error
}

func (f *fakeCore) EnergySites(context.Context, *entity.User) ([]*entity.EnergySite, error) {
	return f.energy.sites, f.energy.err
}
func (f *fakeCore) EnergyNow(_ context.Context, _ *entity.User, q *entity.EnergyQuery) (*entity.EnergyNow, error) {
	f.lastEnergy = q
	return f.energy.now, f.energy.err
}
func (f *fakeCore) EnergySeries(_ context.Context, _ *entity.User, q *entity.EnergyQuery) (*entity.EnergySeries, error) {
	f.lastEnergy = q
	return f.energy.series, f.energy.err
}
func (f *fakeCore) EnergySummary(_ context.Context, _ *entity.User, q *entity.EnergyQuery, withBalance bool) (*entity.EnergySummary, error) {
	f.lastEnergy, f.lastBalance = q, withBalance
	return f.energy.summary, f.energy.err
}
func (f *fakeCore) BatterySessions(_ context.Context, _ *entity.User, q *entity.EnergyQuery) (*entity.BatterySessions, error) {
	f.lastEnergy = q
	return f.energy.sessions, f.energy.err
}

func energyData() *fakeCore {
	core := sampleData()
	ref := entity.EnergySiteRef{AgentId: "elp-agent", Name: "ELP", LocationIds: []string{"ELP"}, Timezone: "Europe/Madrid"}
	wh, w := 3000.0, 3000.0
	from := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	core.energy = fakeEnergy{
		sites: []*entity.EnergySite{{AgentId: "elp-agent", Name: "ELP", Locations: []entity.EnergyLocation{{Id: "ELP"}}}},
		now:   &entity.EnergyNow{Site: ref, Fresh: true, Chargers: &entity.EnergyChargersNow{Sessions: 2, PowerW: 14000}},
		series: &entity.EnergySeries{Site: ref, Bucket: "1h", Points: []entity.EnergyPoint{
			{Start: from, End: from.Add(time.Hour), Coverage: 1, ChargersWh: &wh, ChargersW: &w},
		}},
		summary: &entity.EnergySummary{Site: ref, From: from, To: from.Add(24 * time.Hour),
			Totals:   entity.EnergyFigures{PvWh: 210400, Coverage: 1},
			Chargers: &entity.EnergyChargersPeriod{EnergyWh: 52000, Sessions: 6},
			Balance:  &entity.EnergyBalance{ChargersWh: 52000, FromPvWh: 20000}},
		sessions: &entity.BatterySessions{Site: ref, Total: 1, Sessions: []entity.BatterySession{{Id: 7, CostCents: 234.5}}},
	}
	return core
}

func TestEnergyTools(t *testing.T) {
	core := energyData()
	session := connect(t, newTestServer(t, core).URL, "operator-token")

	tests := []struct {
		name    string
		tool    string
		args    map[string]any
		check   func(t *testing.T, out map[string]any)
		query   *entity.EnergyQuery
		balance bool
	}{
		{name: "sites", tool: "energy_sites", check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["count"])
			assert.Contains(t, out["note"], "agent_id or name")
		}},
		{name: "now by location", tool: "site_energy_now", args: map[string]any{"location_id": "ELP"},
			query: &entity.EnergyQuery{LocationId: "ELP"},
			check: func(t *testing.T, out map[string]any) {
				now := out["now"].(map[string]any)
				assert.EqualValues(t, 2, now["chargers"].(map[string]any)["sessions"])
				assert.Contains(t, out["note"], "fresh")
			}},
		{name: "now by site", tool: "site_energy_now", args: map[string]any{"site": "Merce 5"},
			query: &entity.EnergyQuery{Site: "Merce 5"}},
		{name: "report", tool: "site_energy_report",
			args:  map[string]any{"location_id": "ELP", "from": "2026-12-08", "to": "2026-12-08", "bucket": "15m"},
			query: &entity.EnergyQuery{LocationId: "ELP", From: "2026-12-08", To: "2026-12-08", Bucket: "15m"},
			check: func(t *testing.T, out map[string]any) {
				assert.EqualValues(t, 210400, out["totals"].(map[string]any)["pv_wh"])
				assert.EqualValues(t, 52000, out["chargers"].(map[string]any)["energy_wh"])
				pts := out["points"].([]any)
				require.Len(t, pts, 1)
				assert.EqualValues(t, 3000, pts[0].(map[string]any)["chargers_wh"])
				assert.Equal(t, "2026-12-07T23:00:00Z", out["from"])
			}},
		{name: "balance", tool: "site_energy_balance", args: map[string]any{"location_id": "ELP", "from": "2026-12-08"},
			query: &entity.EnergyQuery{LocationId: "ELP", From: "2026-12-08"}, balance: true,
			check: func(t *testing.T, out map[string]any) {
				assert.EqualValues(t, 20000, out["balance"].(map[string]any)["from_pv_wh"])
				assert.Contains(t, out["note"], "Method")
			}},
		{name: "sessions", tool: "battery_sessions", args: map[string]any{"site": "elp-agent", "limit": 1000, "offset": 5},
			query: &entity.EnergyQuery{Site: "elp-agent", Limit: 500, Offset: 5},
			check: func(t *testing.T, out map[string]any) {
				s := out["sessions"].(map[string]any)
				assert.EqualValues(t, 234.5, s["sessions"].([]any)[0].(map[string]any)["cost_cents"])
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core.lastEnergy = nil
			out, errText := call(t, session, tt.tool, tt.args)
			require.Empty(t, errText)
			if tt.query != nil {
				assert.Equal(t, tt.query, core.lastEnergy)
			}
			if tt.balance {
				assert.True(t, core.lastBalance)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

func TestEnergyToolErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"gok down", fmt.Errorf("%w: gok-cs now: timeout", entity.ErrEnergyUnavailable), "battery and PV data unavailable"},
		{"not configured", entity.ErrEnergyNotConfigured, "not configured"},
		{"unknown site", fmt.Errorf("gok site %q %w", "x", entity.ErrNotFound), "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := energyData()
			core.energy.err = tt.err
			session := connect(t, newTestServer(t, core).URL, "admin-token")
			_, errText := call(t, session, "site_energy_now", map[string]any{"location_id": "ELP"})
			assert.Contains(t, errText, tt.want)
		})
	}
}

func TestBalanceWithoutLocation(t *testing.T) {
	core := energyData()
	core.energy.summary.Chargers, core.energy.summary.Balance = nil, nil
	session := connect(t, newTestServer(t, core).URL, "admin-token")
	out, errText := call(t, session, "site_energy_balance", map[string]any{"site": "Merce 5"})
	require.Empty(t, errText)
	assert.Contains(t, out["balance_note"], "no EVSys location")
}
