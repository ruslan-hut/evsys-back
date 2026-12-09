package core

import (
	"context"
	"evsys-back/entity"
	databasemock "evsys-back/impl/database-mock"
	"evsys-back/impl/gok"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var madrid = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err)
	}
	return loc
}()

func f64(v float64) *float64 { return &v }

type fakeGok struct {
	sites     []gok.Site
	now       *gok.Now
	series    map[string]*gok.Series // by bucket
	energy    *gok.Energy
	sessions  *gok.Sessions
	err       error
	gotFrom   time.Time
	gotTo     time.Time
	gotBucket []string
	gotLimit  int
	gotOffset int
}

func (f *fakeGok) Sites(context.Context) ([]gok.Site, error) { return f.sites, f.err }
func (f *fakeGok) Now(context.Context, string) (*gok.Now, error) {
	return f.now, f.err
}
func (f *fakeGok) Series(_ context.Context, _ string, from, to time.Time, bucket string) (*gok.Series, error) {
	f.gotFrom, f.gotTo = from, to
	f.gotBucket = append(f.gotBucket, bucket)
	if f.err != nil {
		return nil, f.err
	}
	s, ok := f.series[bucket]
	if !ok {
		return nil, fmt.Errorf("no %s series in the fake", bucket)
	}
	return s, nil
}
func (f *fakeGok) Energy(_ context.Context, _ string, from, to time.Time) (*gok.Energy, error) {
	f.gotFrom, f.gotTo = from, to
	return f.energy, f.err
}
func (f *fakeGok) Sessions(_ context.Context, _ string, from, to time.Time, limit, offset int) (*gok.Sessions, error) {
	f.gotFrom, f.gotTo, f.gotLimit, f.gotOffset = from, to, limit, offset
	return f.sessions, f.err
}

// fakeEnergyReports answers the two report queries the energy methods use.
type fakeEnergyReports struct {
	Reports
	load   map[string][]entity.LoadPoint // by location
	totals map[string]*entity.DashboardTotals
}

func (r *fakeEnergyReports) LocationLoad(_ context.Context, from, to time.Time, locationId string, bucket int) ([]entity.LoadPoint, error) {
	if bucket != energyLoadBucket {
		return nil, fmt.Errorf("bucket %d", bucket)
	}
	var out []entity.LoadPoint
	for _, p := range r.load[locationId] {
		if !p.Time.Before(from.Truncate(15*time.Minute)) && !p.Time.After(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *fakeEnergyReports) DashboardTotals(_ context.Context, _, _ time.Time, locationId string) (*entity.DashboardTotals, error) {
	if t, ok := r.totals[locationId]; ok {
		return t, nil
	}
	return &entity.DashboardTotals{}, nil
}

type energyRepo struct {
	*databasemock.MockDB
	chargePoints []*entity.ChargePoint
	locations    []*entity.Location
}

func (r *energyRepo) GetChargePoints(context.Context, int, string) ([]*entity.ChargePoint, error) {
	return r.chargePoints, nil
}
func (r *energyRepo) GetLocations(context.Context) ([]*entity.Location, error) {
	return r.locations, nil
}

type allowAll struct{ Authenticator }

func (allowAll) HasAccess(*entity.User, string) error { return nil }

var (
	energyAdmin  = &entity.User{Username: "boss", Role: "admin", AccessLevel: 10}
	elpSite      = gok.Site{AgentId: "elp-agent", Name: "Electrolinera Pedernoso", Timezone: "Europe/Madrid", EVSysLocationIds: []string{"ELP"}}
	merceSite    = gok.Site{AgentId: "merce-agent", Name: "Merce 5", Timezone: "Europe/Madrid"}
	energyLogger = slog.New(slog.NewTextHandler(io.Discard, nil))
)

func newEnergyCore(g *fakeGok, rep *fakeEnergyReports, repo *energyRepo) *Core {
	if repo == nil {
		repo = &energyRepo{MockDB: databasemock.NewMockDB()}
	}
	if rep == nil {
		rep = &fakeEnergyReports{}
	}
	c := New(energyLogger, repo)
	c.SetAuth(allowAll{})
	c.SetReports(rep)
	if g != nil {
		c.SetGok(g)
	}
	return c
}

func TestEnergyPeriod(t *testing.T) {
	now := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC) // 15:30 in Madrid
	local := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, madrid) }

	tests := []struct {
		name, from, to string
		wantFrom       time.Time
		wantTo         time.Time
		wantErr        bool
	}{
		{"default today so far", "", "", local(2026, 12, 9, 0), now, false},
		{"one local day", "2026-12-08", "2026-12-08", local(2026, 12, 8, 0), local(2026, 12, 9, 0), false},
		{"from alone is that day", "2026-12-08", "", local(2026, 12, 8, 0), local(2026, 12, 9, 0), false},
		{"date range", "2026-12-01", "2026-12-07", local(2026, 12, 1, 0), local(2026, 12, 8, 0), false},
		{"DST day is 23 hours", "2026-03-29", "", local(2026, 3, 29, 0), local(2026, 3, 30, 0), false},
		{"RFC 3339 kept", "2026-12-08T10:00:00Z", "2026-12-08T12:00:00Z", time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC), false},
		{"time without zone is local", "2026-12-08T10:00", "2026-12-08T12:00", local(2026, 12, 8, 10), local(2026, 12, 8, 12), false},
		{"RFC from alone is its local day", "2026-12-08T08:00:00Z", "", time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC), local(2026, 12, 9, 0), false},
		{"RFC from alone today runs to now", "2026-12-09T08:00:00Z", "", time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC), now, false},
		{"end capped at now", "2026-12-09", "2026-12-31", local(2026, 12, 9, 0), now, false},
		{"reversed", "2026-12-08", "2026-12-01", time.Time{}, time.Time{}, true},
		{"unreadable", "yesterday", "", time.Time{}, time.Time{}, true},
		{"future", "2026-12-10", "", time.Time{}, time.Time{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, err := energyPeriod(tt.from, tt.to, madrid, now)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.True(t, tt.wantFrom.Equal(from), "from %v, want %v", from, tt.wantFrom)
			assert.True(t, tt.wantTo.Equal(to), "to %v, want %v", to, tt.wantTo)
		})
	}
	from, to, _ := energyPeriod("2026-03-29", "", madrid, now)
	assert.Equal(t, 23*time.Hour, to.Sub(from))
}

func TestFindEnergySite(t *testing.T) {
	shared := gok.Site{AgentId: "other", Name: "Other", EVSysLocationIds: []string{"SHARED"}}
	shared2 := gok.Site{AgentId: "other2", Name: "Other 2", EVSysLocationIds: []string{"SHARED"}}
	twin1 := gok.Site{AgentId: "twin-old", Name: "Twin"}
	twin2 := gok.Site{AgentId: "twin-new", Name: "Twin", Online: true}
	g := &fakeGok{sites: []gok.Site{elpSite, merceSite, shared, shared2, twin1, twin2}}
	c := newEnergyCore(g, nil, nil)

	tests := []struct {
		name      string
		q         entity.EnergyQuery
		wantAgent string
		notFound  bool
		wantErr   string
	}{
		{name: "by location", q: entity.EnergyQuery{LocationId: "ELP"}, wantAgent: "elp-agent"},
		{name: "site by location id", q: entity.EnergyQuery{Site: "ELP"}, wantAgent: "elp-agent"},
		{name: "site by agent", q: entity.EnergyQuery{Site: "merce-agent"}, wantAgent: "merce-agent"},
		{name: "site by name", q: entity.EnergyQuery{Site: " merce 5 "}, wantAgent: "merce-agent"},
		{name: "location id is not a name", q: entity.EnergyQuery{LocationId: "Merce 5"}, notFound: true},
		{name: "unknown", q: entity.EnergyQuery{Site: "nowhere"}, notFound: true},
		{name: "nothing given", q: entity.EnergyQuery{}, wantErr: "required"},
		{name: "name of several sites", q: entity.EnergyQuery{Site: "twin"}, wantErr: "twin-old offline, twin-new online"},
		{name: "agent of a shared name", q: entity.EnergyQuery{Site: "twin-new"}, wantAgent: "twin-new"},
		{name: "two sites for a location", q: entity.EnergyQuery{LocationId: "SHARED"}, wantErr: "several gok sites"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site, err := c.findEnergySite(context.Background(), &tt.q)
			switch {
			case tt.notFound:
				assert.ErrorIs(t, err, entity.ErrNotFound)
			case tt.wantErr != "":
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, tt.wantAgent, site.site.AgentId)
				assert.Equal(t, "Europe/Madrid", site.loc.String())
			}
		})
	}
}

func TestEnergyAccess(t *testing.T) {
	ctx := context.Background()
	q := &entity.EnergyQuery{LocationId: "ELP"}

	c := newEnergyCore(nil, nil, nil)
	_, err := c.EnergyNow(ctx, energyAdmin, q)
	assert.ErrorIs(t, err, entity.ErrEnergyNotConfigured)

	c = New(energyLogger, databasemock.NewMockDB())
	c.SetAuth(allowAll{})
	c.SetReports(&fakeEnergyReports{})
	c.SetGok(&fakeGok{sites: []gok.Site{elpSite}})
	_, err = c.EnergySites(ctx, &entity.User{Username: "driver", Role: "user"})
	assert.Error(t, err, "power users only")

	unavailable := fmt.Errorf("%w: gok-cs sites: connection refused", entity.ErrEnergyUnavailable)
	c = newEnergyCore(&fakeGok{err: unavailable}, nil, nil)
	_, err = c.EnergyNow(ctx, energyAdmin, q)
	assert.ErrorIs(t, err, entity.ErrEnergyUnavailable, "an unreadable gok-cs is an error, not zeros")
}

func TestEnergySites(t *testing.T) {
	g := &fakeGok{sites: []gok.Site{
		merceSite,
		{AgentId: "elp-agent", Name: "Electrolinera Pedernoso", Timezone: "", EVSysLocationIds: []string{"ELP"},
			Batteries: []gok.Battery{{Name: "ess", Driver: "huawei", Enabled: true, CapacityKWh: f64(430)}}},
	}}
	repo := &energyRepo{MockDB: databasemock.NewMockDB(), locations: []*entity.Location{{Id: "ELP", Name: "Pedernoso"}}}
	sites, err := newEnergyCore(g, nil, repo).EnergySites(context.Background(), energyAdmin)
	require.NoError(t, err)
	require.Len(t, sites, 2)
	assert.Equal(t, "Electrolinera Pedernoso", sites[0].Name, "sorted by name")
	assert.Equal(t, "Europe/Madrid", sites[0].Timezone, "default timezone")
	assert.Equal(t, []entity.EnergyLocation{{Id: "ELP", Name: "Pedernoso"}}, sites[0].Locations)
	assert.Equal(t, 430000.0, *sites[0].Batteries[0].CapacityWh)
	assert.Empty(t, sites[1].Locations)
	assert.NotNil(t, sites[1].Locations, "an empty list, not null")
}

func TestEnergyNow(t *testing.T) {
	measured := time.Date(2026, 12, 9, 14, 0, 0, 0, madrid)
	g := &fakeGok{
		sites: []gok.Site{elpSite, merceSite},
		now: &gok.Now{
			AgentId: "elp-agent", Online: true, ServerTime: measured,
			Site:      gok.SiteNow{Readings: gok.Readings{Soc: f64(55), BatteryW: f64(5000), PvW: f64(8000), GridImportW: f64(2000), LoadW: f64(15000)}, Fresh: true},
			Batteries: []gok.BatteryNow{{Battery: "ess", Readings: gok.Readings{Soc: f64(55)}, DischargeableKWh: f64(120), MeasuredAt: &measured, Fresh: true}},
			Alarms:    []gok.Alarm{{Kind: "battery_unreachable", Battery: "ess", StartedAt: measured, Active: true}},
		},
	}
	db := databasemock.NewMockDB()
	for i, cp := range []string{"CP1", "CP2", "ELSEWHERE"} {
		db.SeedTransaction(&entity.Transaction{TransactionId: i + 1, ChargePointId: cp})
		db.SeedChargeState(&entity.ChargeState{TransactionId: i + 1, ChargePointId: cp, PowerRate: 7000})
	}
	repo := &energyRepo{MockDB: db, chargePoints: []*entity.ChargePoint{
		{Id: "CP1", LocationId: "ELP"}, {Id: "CP2", LocationId: "ELP"}, {Id: "ELSEWHERE", LocationId: "OTHER"},
	}}
	c := newEnergyCore(g, nil, repo)

	now, err := c.EnergyNow(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP"})
	require.NoError(t, err)
	assert.Equal(t, 15000.0, *now.LoadW)
	assert.True(t, now.Fresh)
	assert.Equal(t, measured.UTC(), *now.MeasuredAt)
	assert.Equal(t, time.UTC, now.MeasuredAt.Location())
	assert.Equal(t, 120000.0, *now.Batteries[0].DischargeableWh)
	assert.Equal(t, &entity.EnergyChargersNow{Sessions: 2, PowerW: 14000}, now.Chargers)
	require.Len(t, now.Alarms, 1)
	assert.Equal(t, []string{"ELP"}, now.Site.LocationIds)

	now, err = c.EnergyNow(context.Background(), energyAdmin, &entity.EnergyQuery{Site: "Merce 5"})
	require.NoError(t, err)
	assert.Nil(t, now.Chargers, "no location, no chargers")
	assert.Equal(t, []string{}, now.Site.LocationIds)
}

// hourly series of the local day 2026-03-29 (23 hours, DST), as gok-cs sends
// it, with 1 kW of PV in every hour.
func dstDaySeries() *gok.Series {
	start := time.Date(2026, 3, 29, 0, 0, 0, 0, madrid)
	s := &gok.Series{Bucket: "1h"}
	for t := start; t.Before(time.Date(2026, 3, 30, 0, 0, 0, 0, madrid)); t = t.Add(time.Hour) {
		s.Site = append(s.Site, gok.Point{Start: t, End: t.Add(time.Hour), PvW: f64(1000), Coverage: 1})
	}
	return s
}

func TestEnergySeriesChargers(t *testing.T) {
	g := &fakeGok{sites: []gok.Site{elpSite, merceSite}, series: map[string]*gok.Series{"1h": dstDaySeries()}}
	first := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC) // 00:00 local
	rep := &fakeEnergyReports{load: map[string][]entity.LoadPoint{"ELP": {
		{Time: first, PowerW: 4000},                        // 1 kWh in the first hour
		{Time: first.Add(45 * time.Minute), PowerW: 8000},  // 2 kWh, still the first hour
		{Time: first.Add(60 * time.Minute), PowerW: 12000}, // 3 kWh in the second
		{Time: time.Date(2026, 3, 29, 21, 45, 0, 0, time.UTC), PowerW: 400},
	}}}
	c := newEnergyCore(g, rep, nil)

	series, err := c.EnergySeries(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-03-29"})
	require.NoError(t, err)
	assert.Equal(t, []string{"1h"}, g.gotBucket, "one day defaults to hours")
	assert.True(t, time.Date(2026, 3, 29, 0, 0, 0, 0, madrid).Equal(g.gotFrom))
	assert.True(t, time.Date(2026, 3, 30, 0, 0, 0, 0, madrid).Equal(g.gotTo))
	require.Len(t, series.Points, 23)
	assert.Equal(t, 3000.0, *series.Points[0].ChargersWh)
	assert.Equal(t, 3000.0, *series.Points[0].ChargersW)
	assert.Equal(t, 3000.0, *series.Points[1].ChargersWh)
	assert.Equal(t, 0.0, *series.Points[5].ChargersWh, "no sessions is zero, not null")
	assert.Equal(t, 100.0, *series.Points[22].ChargersWh, "last local hour")
	assert.Equal(t, time.UTC, series.Points[0].Start.Location())

	g.series["1d"] = &gok.Series{Bucket: "1d"}
	_, err = c.EnergySeries(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-03-01", To: "2026-03-29"})
	require.NoError(t, err)
	assert.Equal(t, "1d", g.gotBucket[len(g.gotBucket)-1], "long periods default to days")

	_, err = c.EnergySeries(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-03-29", Bucket: "5m"})
	assert.ErrorIs(t, err, entity.ErrEnergyQuery)
	_, err = c.EnergySeries(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2025-12-01", To: "2026-03-29", Bucket: "15m"})
	assert.ErrorContains(t, err, "longer bucket", "over gok's 5000 intervals")

	series, err = c.EnergySeries(context.Background(), energyAdmin, &entity.EnergyQuery{Site: "merce-agent", From: "2026-03-29"})
	require.NoError(t, err)
	assert.Nil(t, series.Points[0].ChargersWh, "no location, no chargers")
}

func TestEnergyBalance(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 8, 10, m, 0, 0, time.UTC) }
	site := []gok.Point{
		{Start: at(0), PvW: f64(6000), BatteryW: f64(-2000), GridImportW: f64(2000), Coverage: 1}, // PV 3/4, grid 1/4
		{Start: at(15), PvW: f64(0), BatteryW: f64(5000), GridImportW: f64(-1000), Coverage: 1},   // battery only
		{Start: at(30), PvW: nil, BatteryW: nil, GridImportW: nil, Coverage: 0},                   // no data
		{Start: at(45), PvW: f64(0), BatteryW: f64(0), GridImportW: f64(0), Coverage: 1},          // nothing flowing
	}
	load := map[time.Time]float64{at(0): 400, at(15): 1000, at(30): 250, at(45): 50, at(60): 10, at(90): 0}

	b := energyBalance(site, load)
	assert.Equal(t, 1710.0, b.ChargersWh)
	assert.Equal(t, 300.0, b.FromPvWh)
	assert.Equal(t, 100.0, b.FromGridWh)
	assert.Equal(t, 1000.0, b.FromBatteryWh)
	assert.Equal(t, 310.0, b.UnattributedWh, "no data, nothing flowing, beyond the series")
	assert.Equal(t, 0.214, *b.PvShare)
	assert.Equal(t, 0.714, *b.BatteryShare)
	assert.Equal(t, 0.071, *b.GridShare)

	empty := energyBalance(site, nil)
	assert.Nil(t, empty.PvShare)
}

func TestEnergySummary(t *testing.T) {
	g := &fakeGok{
		sites: []gok.Site{elpSite, merceSite},
		energy: &gok.Energy{
			Site:      gok.EnergyFigures{PvKWh: 210.4, LoadKWh: 512.9, ImportKWh: 340.2, ChargeKWh: 180, DischargeKWh: 171.3, GridChargeKWh: 120.5, Minutes: 1440, ExpectedMinutes: 1440, Coverage: 1},
			Batteries: []gok.BatteryEnergy{{Battery: "ess", EnergyFigures: gok.EnergyFigures{PvKWh: 210.4, SocMin: f64(12)}}},
		},
		series: map[string]*gok.Series{"15m": {Bucket: "15m", Site: []gok.Point{
			{Start: time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC), PvW: f64(0), GridImportW: f64(10000), Coverage: 1},
		}}},
	}
	rep := &fakeEnergyReports{
		load:   map[string][]entity.LoadPoint{"ELP": {{Time: time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC), PowerW: 8000}}},
		totals: map[string]*entity.DashboardTotals{"ELP": {Transactions: 3, EnergyWh: 4100}},
	}
	c := newEnergyCore(g, rep, nil)
	ctx := context.Background()

	s, err := c.EnergySummary(ctx, energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-12-08", To: "2026-12-08"}, true)
	require.NoError(t, err)
	assert.Equal(t, 210400.0, s.Totals.PvWh)
	assert.Equal(t, 120500.0, s.Totals.GridChargeWh)
	assert.Equal(t, 12.0, *s.Batteries[0].SocMin)
	assert.Equal(t, &entity.EnergyChargersPeriod{EnergyWh: 2000, Sessions: 3, SessionsEnergyWh: 4100}, s.Chargers)
	require.NotNil(t, s.Balance)
	assert.Equal(t, 2000.0, s.Balance.FromGridWh)
	assert.Equal(t, 1.0, *s.Balance.GridShare)

	s, err = c.EnergySummary(ctx, energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-10-01", To: "2026-12-08"}, true)
	require.NoError(t, err)
	assert.Nil(t, s.Balance)
	assert.Contains(t, s.BalanceNote, "31 days")

	s, err = c.EnergySummary(ctx, energyAdmin, &entity.EnergyQuery{Site: "Merce 5", From: "2026-12-08"}, true)
	require.NoError(t, err)
	assert.Nil(t, s.Chargers)
	assert.Nil(t, s.Balance)

	_, err = c.EnergySummary(ctx, energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2024-01-01", To: "2026-01-01"}, false)
	assert.ErrorContains(t, err, "at most")
}

func TestBatterySessions(t *testing.T) {
	ended := time.Date(2026, 12, 8, 12, 0, 0, 0, madrid)
	g := &fakeGok{
		sites: []gok.Site{elpSite},
		sessions: &gok.Sessions{
			Summaries: []gok.SessionSummary{{BatteryName: "ess", ChargeEnergyWh: 50000, ChargeCostEur: -4.123, NetCostEur: 1.5}},
			Sessions:  []gok.Session{{Id: 7, BatteryName: "ess", Type: "discharge", StartedAt: ended.Add(-time.Hour), EndedAt: &ended, DurationSeconds: 3600, EnergyWh: 20000, CostEur: 2.345}},
			Total:     41,
		},
	}
	c := newEnergyCore(g, nil, nil)

	tests := []struct {
		name                  string
		limit, offset         int
		wantLimit, wantOffset int
	}{
		{"defaults", 0, 0, 100, 0},
		{"capped", 1000, 20, 500, 20},
		{"negative offset", 10, -5, 10, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := c.BatterySessions(context.Background(), energyAdmin, &entity.EnergyQuery{LocationId: "ELP", From: "2026-12-08", Limit: tt.limit, Offset: tt.offset})
			require.NoError(t, err)
			assert.Equal(t, tt.wantLimit, g.gotLimit)
			assert.Equal(t, tt.wantOffset, g.gotOffset)
			assert.EqualValues(t, 41, out.Total)
			assert.Equal(t, -412.3, out.Summaries[0].ChargeCostCents)
			assert.Equal(t, 234.5, out.Sessions[0].CostCents)
			assert.Equal(t, 60.0, out.Sessions[0].DurationMinutes)
			assert.Equal(t, ended.UTC(), *out.Sessions[0].EndedAt)
		})
	}
}
