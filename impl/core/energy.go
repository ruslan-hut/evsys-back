package core

import (
	"context"
	"evsys-back/entity"
	"evsys-back/impl/gok"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// GokClient reads the gok sites from gok-cs; implemented by impl/gok.
type GokClient interface {
	Sites(ctx context.Context) ([]gok.Site, error)
	Now(ctx context.Context, agentId string) (*gok.Now, error)
	Series(ctx context.Context, agentId string, from, to time.Time, bucket string) (*gok.Series, error)
	Energy(ctx context.Context, agentId string, from, to time.Time) (*gok.Energy, error)
	Sessions(ctx context.Context, agentId string, from, to time.Time, limit, offset int) (*gok.Sessions, error)
}

const (
	// energyLoadBucket is the step, in minutes, at which the charging load
	// is read; every gok interval (15m, 1h, 1d) is made of whole steps.
	energyLoadBucket = 15
	// maxEnergySpan and maxBalanceSpan bound a period: the balance needs the
	// 15 minute series, which gok-cs keeps 90 days and serves at most 5000
	// intervals of.
	maxEnergySpan  = 366 * 24 * time.Hour
	maxBalanceSpan = 31 * 24 * time.Hour
	// maxSeriesIntervals is what gok-cs serves in one series.
	maxSeriesIntervals = 5000

	defaultEnergyTimezone = "Europe/Madrid"
	defaultSessionsLimit  = 100
	maxSessionsLimit      = 500
)

var energyBucketSteps = map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour}

func queryError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", entity.ErrEnergyQuery, fmt.Sprintf(format, args...))
}

// SetGok connects the battery and PV data of gok-cs.
func (c *Core) SetGok(g GokClient) {
	c.gok = g
}

func (c *Core) energyAccess(user *entity.User) error {
	if err := c.checkSubsystemAccess(user, subSystemReports); err != nil {
		return err
	}
	if err := c.requirePowerUser(user); err != nil {
		return err
	}
	if c.gok == nil {
		return entity.ErrEnergyNotConfigured
	}
	return nil
}

// energySite is a gok site resolved for a query.
type energySite struct {
	site gok.Site
	loc  *time.Location
}

func (s *energySite) ref() entity.EnergySiteRef {
	ids := s.site.EVSysLocationIds
	if ids == nil {
		ids = []string{}
	}
	return entity.EnergySiteRef{
		AgentId:     s.site.AgentId,
		Name:        s.site.Name,
		LocationIds: ids,
		Timezone:    s.loc.String(),
	}
}

// findEnergySite resolves the query's site: LocationId by the locations a
// site serves, Site by location, agent id or name, in that order.
func (c *Core) findEnergySite(ctx context.Context, q *entity.EnergyQuery) (*energySite, error) {
	locationId := strings.TrimSpace(q.LocationId)
	key := strings.TrimSpace(q.Site)
	if locationId == "" && key == "" {
		return nil, queryError("location_id or site is required")
	}
	sites, err := c.gok.Sites(ctx)
	if err != nil {
		return nil, err
	}
	byLocation := func(id string) ([]gok.Site, error) {
		var found []gok.Site
		for _, s := range sites {
			if slices.Contains(s.EVSysLocationIds, id) {
				found = append(found, s)
			}
		}
		if len(found) > 1 {
			names := make([]string, 0, len(found))
			for _, s := range found {
				names = append(names, s.Name)
			}
			return nil, queryError("location %s is served by several gok sites (%s): name one with site", id, strings.Join(names, ", "))
		}
		return found, nil
	}

	var match []gok.Site
	if locationId != "" {
		if match, err = byLocation(locationId); err != nil {
			return nil, err
		}
		if len(match) == 0 {
			return nil, fmt.Errorf("no gok site serves location %s: %w", locationId, entity.ErrNotFound)
		}
	} else {
		if match, err = byLocation(key); err != nil {
			return nil, err
		}
		for _, s := range sites {
			if len(match) > 0 {
				break
			}
			if s.AgentId == key {
				match = append(match, s)
			}
		}
		if len(match) == 0 {
			for _, s := range sites {
				if strings.EqualFold(strings.TrimSpace(s.Name), key) {
					match = append(match, s)
				}
			}
			if len(match) > 1 {
				ids := make([]string, 0, len(match))
				for _, s := range match {
					state := "offline"
					if s.Online {
						state = "online"
					}
					ids = append(ids, s.AgentId+" "+state)
				}
				return nil, queryError("several gok sites are named %q (%s): give the agent id", key, strings.Join(ids, ", "))
			}
		}
		if len(match) == 0 {
			return nil, fmt.Errorf("gok site %q %w: give a location id, an agent id or a site name", key, entity.ErrNotFound)
		}
	}
	site := match[0]
	return &energySite{site: site, loc: siteLocation(site.Timezone)}, nil
}

func siteLocation(name string) *time.Location {
	if name == "" {
		name = defaultEnergyTimezone
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	if loc, err := time.LoadLocation(defaultEnergyTimezone); err == nil {
		return loc
	}
	return time.UTC
}

// energyPeriod reads from/to in the site's calendar, as gok-cs does: RFC 3339
// as given, a time without zone or a date as local. A date in from is that
// day's start, in to the whole day; from alone is its local day, as in
// gok-cs.
// Without either it is today so far. The end never passes now.
func energyPeriod(from, to string, loc *time.Location, now time.Time) (time.Time, time.Time, error) {
	_, todayStart := localDay(now, loc)
	start, end := todayStart, now
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from != "" {
		t, _, err := parseLocal(from, loc)
		if err != nil {
			return time.Time{}, time.Time{}, queryError("from: %v", err)
		}
		start = t
		if to == "" {
			end = nextLocalDay(t, loc)
		}
	}
	if to != "" {
		t, isDate, err := parseLocal(to, loc)
		if err != nil {
			return time.Time{}, time.Time{}, queryError("to: %v", err)
		}
		end = t
		if isDate {
			end = nextLocalDay(t, loc)
		}
	}
	if end.After(now) {
		end = now
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, queryError("'to' (%s) must be after 'from' (%s)", end.Format(time.RFC3339), start.Format(time.RFC3339))
	}
	return start, end, nil
}

func parseLocal(value string, loc *time.Location) (time.Time, bool, error) {
	if t, err := time.ParseInLocation(time.DateOnly, value, loc); err == nil {
		return t, true, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, false, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, value, loc); err == nil {
			return t, false, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("cannot read %q: use RFC 3339 or a date (YYYY-MM-DD) of the site", value)
}

func localDay(t time.Time, loc *time.Location) (time.Time, time.Time) {
	l := t.In(loc)
	start := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	return l, start
}

func nextLocalDay(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, loc)
}

// EnergySites lists the gok sites with the EVSys locations they serve.
func (c *Core) EnergySites(ctx context.Context, user *entity.User) ([]*entity.EnergySite, error) {
	if err := c.energyAccess(user); err != nil {
		return nil, err
	}
	sites, err := c.gok.Sites(ctx)
	if err != nil {
		return nil, err
	}
	locations, err := c.repo.GetLocations(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(locations))
	for _, l := range locations {
		names[l.Id] = l.Name
	}
	out := make([]*entity.EnergySite, 0, len(sites))
	for _, s := range sites {
		site := &entity.EnergySite{
			AgentId:          s.AgentId,
			Name:             s.Name,
			Timezone:         siteLocation(s.Timezone).String(),
			Online:           s.Online,
			TelemetryStalled: s.TelemetryStalled,
			LastSeen:         utcPtr(s.LastSeen),
			Locations:        make([]entity.EnergyLocation, 0, len(s.EVSysLocationIds)),
			Batteries:        make([]entity.EnergyBattery, 0, len(s.Batteries)),
		}
		for _, id := range s.EVSysLocationIds {
			site.Locations = append(site.Locations, entity.EnergyLocation{Id: id, Name: names[id]})
		}
		for _, b := range s.Batteries {
			site.Batteries = append(site.Batteries, entity.EnergyBattery{
				Name: b.Name, Driver: b.Driver, Enabled: b.Enabled, CapacityWh: kwhPtr(b.CapacityKWh),
			})
		}
		out = append(out, site)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// EnergyNow is a site's state now, with the EVSys sessions running at its
// locations.
func (c *Core) EnergyNow(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.EnergyNow, error) {
	if err := c.energyAccess(user); err != nil {
		return nil, err
	}
	site, err := c.findEnergySite(ctx, q)
	if err != nil {
		return nil, err
	}
	now, err := c.gok.Now(ctx, site.site.AgentId)
	if err != nil {
		return nil, err
	}
	out := &entity.EnergyNow{
		Site:             site.ref(),
		Online:           now.Online,
		TelemetryStalled: now.TelemetryStalled,
		Fresh:            now.Site.Fresh,
		ServerTime:       now.ServerTime.UTC(),
		EnergyReadings:   readings(now.Site.Readings),
		Batteries:        make([]entity.EnergyBatteryNow, 0, len(now.Batteries)),
		Alarms:           make([]entity.EnergyAlarm, 0, len(now.Alarms)),
	}
	for _, b := range now.Batteries {
		out.Batteries = append(out.Batteries, entity.EnergyBatteryNow{
			Battery:         b.Battery,
			EnergyReadings:  readings(b.Readings),
			DischargeableWh: kwhPtr(b.DischargeableKWh),
			Mode:            b.Mode,
			Status:          b.Status,
			MeasuredAt:      utcPtr(b.MeasuredAt),
			Fresh:           b.Fresh,
		})
		if b.MeasuredAt != nil && (out.MeasuredAt == nil || b.MeasuredAt.After(*out.MeasuredAt)) {
			out.MeasuredAt = utcPtr(b.MeasuredAt)
		}
	}
	for _, a := range now.Alarms {
		out.Alarms = append(out.Alarms, alarm(a))
	}
	if len(site.site.EVSysLocationIds) > 0 {
		out.Chargers, err = c.chargersNow(ctx, user, site.site.EVSysLocationIds)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *Core) chargersNow(ctx context.Context, user *entity.User, locationIds []string) (*entity.EnergyChargersNow, error) {
	chargePoints, err := c.repo.GetChargePoints(ctx, user.AccessLevel, "")
	if err != nil {
		return nil, err
	}
	inScope := make(map[string]bool)
	for _, cp := range chargePoints {
		if slices.Contains(locationIds, cp.LocationId) {
			inScope[cp.Id] = true
		}
	}
	sessions, err := c.repo.GetAllActiveTransactions(ctx, user.AccessLevel)
	if err != nil {
		return nil, err
	}
	out := &entity.EnergyChargersNow{}
	for _, s := range sessions {
		if inScope[s.ChargePointId] {
			out.Sessions++
			out.PowerW += float64(s.PowerRate)
		}
	}
	return out, nil
}

// EnergySeries is a site's powers per interval of q.Bucket (15m, 1h or 1d;
// 1h up to three days and 1d beyond when empty), with the charging power of
// its locations in the same intervals.
func (c *Core) EnergySeries(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.EnergySeries, error) {
	if err := c.energyAccess(user); err != nil {
		return nil, err
	}
	site, err := c.findEnergySite(ctx, q)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	from, to, err := energyPeriod(q.From, q.To, site.loc, now)
	if err != nil {
		return nil, err
	}
	if to.Sub(from) > maxEnergySpan {
		return nil, queryError("period of %.0f days: at most %.0f", to.Sub(from).Hours()/24, maxEnergySpan.Hours()/24)
	}
	bucket := strings.TrimSpace(q.Bucket)
	if bucket == "" {
		bucket = "1h"
		if to.Sub(from) > 3*24*time.Hour {
			bucket = "1d"
		}
	}
	step, ok := energyBucketSteps[bucket]
	if !ok {
		return nil, queryError("bucket=%q: expected 15m, 1h or 1d", bucket)
	}
	if n := to.Sub(from) / step; n > maxSeriesIntervals {
		return nil, queryError("%d intervals of %s: at most %d, use a longer bucket or a shorter period", n, bucket, maxSeriesIntervals)
	}
	series, err := c.gok.Series(ctx, site.site.AgentId, from, to, bucket)
	if err != nil {
		return nil, err
	}
	out := &entity.EnergySeries{
		Site:      site.ref(),
		Bucket:    bucket,
		From:      from.UTC(),
		To:        to.UTC(),
		Points:    points(series.Site),
		Batteries: make([]entity.EnergyBatterySeries, 0, len(series.Batteries)),
	}
	for _, b := range series.Batteries {
		out.Batteries = append(out.Batteries, entity.EnergyBatterySeries{Battery: b.Battery, Points: points(b.Points)})
	}
	// The charging is read over [from, to) like the summary, so that the
	// points add up to it; gok's edge intervals reach past an off-grid
	// from or to, but their means cover only the period too.
	if len(site.site.EVSysLocationIds) > 0 && len(out.Points) > 0 {
		load, err := c.chargersLoad(ctx, site.site.EVSysLocationIds, from, to)
		if err != nil {
			return nil, err
		}
		addChargers(out.Points, load, now)
	}
	return out, nil
}

// chargersLoad is the charging energy of the locations in Wh per
// energyLoadBucket step within [from, to), keyed by the step's start.
func (c *Core) chargersLoad(ctx context.Context, locationIds []string, from, to time.Time) (map[time.Time]float64, error) {
	energy := make(map[time.Time]float64)
	for _, id := range locationIds {
		load, err := c.reports.LocationLoad(ctx, from, to, id, energyLoadBucket)
		if err != nil {
			return nil, err
		}
		// The samples are already within [from, to]; a step starting at to
		// holds only a sample taken exactly then, which belongs to the next
		// period.
		for _, p := range load {
			if !p.Time.Before(to) {
				continue
			}
			energy[p.Time.UTC()] += p.PowerW * energyLoadBucket / 60
		}
	}
	return energy, nil
}

// addChargers puts the charging energy of each step into the interval that
// holds it. The mean power is over the part of the interval already past.
func addChargers(pts []entity.EnergyPoint, load map[time.Time]float64, now time.Time) {
	sums := make([]float64, len(pts))
	for start, wh := range load {
		i := sort.Search(len(pts), func(i int) bool { return pts[i].End.After(start) })
		if i < len(pts) && !start.Before(pts[i].Start) {
			sums[i] += wh
		}
	}
	for i := range pts {
		end := pts[i].End
		if end.After(now) {
			end = now
		}
		wh := round1(sums[i])
		pts[i].ChargersWh = &wh
		w := 0.0
		if hours := end.Sub(pts[i].Start).Hours(); hours > 0 {
			w = round1(sums[i] / hours)
		}
		pts[i].ChargersW = &w
	}
}

// EnergySummary is a site's energy over a period, with the charging energy of
// its locations and, for periods up to maxBalanceSpan when withBalance is
// set, the split of that energy by source.
func (c *Core) EnergySummary(ctx context.Context, user *entity.User, q *entity.EnergyQuery, withBalance bool) (*entity.EnergySummary, error) {
	if err := c.energyAccess(user); err != nil {
		return nil, err
	}
	site, err := c.findEnergySite(ctx, q)
	if err != nil {
		return nil, err
	}
	from, to, err := energyPeriod(q.From, q.To, site.loc, time.Now())
	if err != nil {
		return nil, err
	}
	if to.Sub(from) > maxEnergySpan {
		return nil, queryError("period of %.0f days: at most %.0f", to.Sub(from).Hours()/24, maxEnergySpan.Hours()/24)
	}
	energy, err := c.gok.Energy(ctx, site.site.AgentId, from, to)
	if err != nil {
		return nil, err
	}
	out := &entity.EnergySummary{
		Site:      site.ref(),
		From:      from.UTC(),
		To:        to.UTC(),
		Totals:    figures(energy.Site),
		Batteries: make([]entity.EnergyBatteryFigures, 0, len(energy.Batteries)),
	}
	for _, b := range energy.Batteries {
		out.Batteries = append(out.Batteries, entity.EnergyBatteryFigures{Battery: b.Battery, EnergyFigures: figures(b.EnergyFigures)})
	}
	locationIds := site.site.EVSysLocationIds
	if len(locationIds) == 0 {
		return out, nil
	}

	load, err := c.chargersLoad(ctx, locationIds, from, to)
	if err != nil {
		return nil, err
	}
	chargers := &entity.EnergyChargersPeriod{}
	for _, wh := range load {
		chargers.EnergyWh += wh
	}
	chargers.EnergyWh = round1(chargers.EnergyWh)
	for _, id := range locationIds {
		totals, err := c.reports.DashboardTotals(ctx, from, to, id)
		if err != nil {
			return nil, err
		}
		chargers.Sessions += totals.Transactions
		chargers.SessionsEnergyWh += totals.EnergyWh
	}
	out.Chargers = chargers

	if !withBalance {
		return out, nil
	}
	if to.Sub(from) > maxBalanceSpan {
		out.BalanceNote = fmt.Sprintf("the balance covers periods of up to %.0f days", maxBalanceSpan.Hours()/24)
		return out, nil
	}
	series, err := c.gok.Series(ctx, site.site.AgentId, from, to, "15m")
	if err != nil {
		return nil, err
	}
	balance := energyBalance(series.Site, load)
	out.Balance = &balance
	return out, nil
}

// energyBalance splits the charging energy of each 15 minute step by the
// sources of the site in the same interval: PV, battery discharge and grid
// import, in proportion to their mean powers. Steps without an interval with
// data stay unattributed.
func energyBalance(site []gok.Point, load map[time.Time]float64) entity.EnergyBalance {
	byStart := make(map[time.Time]gok.Point, len(site))
	for _, p := range site {
		byStart[p.Start.UTC()] = p
	}
	var b entity.EnergyBalance
	for start, wh := range load {
		if wh <= 0 {
			continue
		}
		b.ChargersWh += wh
		p, ok := byStart[start]
		if !ok || p.Coverage <= 0 {
			b.UnattributedWh += wh
			continue
		}
		pv := positive(p.PvW)
		discharge := positive(p.BatteryW)
		imp := positive(p.GridImportW)
		total := pv + discharge + imp
		if total <= 0 {
			b.UnattributedWh += wh
			continue
		}
		b.FromPvWh += wh * pv / total
		b.FromBatteryWh += wh * discharge / total
		b.FromGridWh += wh * imp / total
	}
	attributed := b.FromPvWh + b.FromBatteryWh + b.FromGridWh
	if attributed > 0 {
		b.PvShare = share(b.FromPvWh, attributed)
		b.BatteryShare = share(b.FromBatteryWh, attributed)
		b.GridShare = share(b.FromGridWh, attributed)
	}
	b.ChargersWh = round1(b.ChargersWh)
	b.FromPvWh = round1(b.FromPvWh)
	b.FromBatteryWh = round1(b.FromBatteryWh)
	b.FromGridWh = round1(b.FromGridWh)
	b.UnattributedWh = round1(b.UnattributedWh)
	return b
}

// BatterySessions lists the battery sessions of a site that started in the
// period, one page of q.Limit (default 100, at most 500).
func (c *Core) BatterySessions(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.BatterySessions, error) {
	if err := c.energyAccess(user); err != nil {
		return nil, err
	}
	site, err := c.findEnergySite(ctx, q)
	if err != nil {
		return nil, err
	}
	from, to, err := energyPeriod(q.From, q.To, site.loc, time.Now())
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultSessionsLimit
	}
	limit = min(limit, maxSessionsLimit)
	offset := max(q.Offset, 0)
	page, err := c.gok.Sessions(ctx, site.site.AgentId, from, to, limit, offset)
	if err != nil {
		return nil, err
	}
	out := &entity.BatterySessions{
		Site:      site.ref(),
		From:      from.UTC(),
		To:        to.UTC(),
		Summaries: make([]entity.BatterySessionSummary, 0, len(page.Summaries)),
		Sessions:  make([]entity.BatterySession, 0, len(page.Sessions)),
		Total:     page.Total,
		Limit:     limit,
		Offset:    offset,
	}
	for _, s := range page.Summaries {
		out.Summaries = append(out.Summaries, entity.BatterySessionSummary{
			Battery:            s.BatteryName,
			ChargeWh:           round1(s.ChargeEnergyWh),
			ChargeCostCents:    cents(s.ChargeCostEur),
			DischargeWh:        round1(s.DischargeEnergyWh),
			DischargeCostCents: cents(s.DischargeCostEur),
			NetCostCents:       cents(s.NetCostEur),
			ActiveCharge:       s.ActiveCharge,
			ActiveDischarge:    s.ActiveDischarge,
		})
	}
	for _, s := range page.Sessions {
		out.Sessions = append(out.Sessions, entity.BatterySession{
			Id:              s.Id,
			Battery:         s.BatteryName,
			Type:            s.Type,
			StartedAt:       s.StartedAt.UTC(),
			EndedAt:         utcPtr(s.EndedAt),
			DurationMinutes: round1(s.DurationSeconds / 60),
			EnergyWh:        round1(s.EnergyWh),
			AvgPowerW:       round1(s.AvgPowerW),
			PeakPowerW:      round1(s.PeakPowerW),
			SocStart:        s.SocStart,
			SocEnd:          s.SocEnd,
			AvgPriceEurMWh:  s.AvgPriceEurMWh,
			CostCents:       cents(s.CostEur),
		})
	}
	return out, nil
}

// --- conversions ---

func readings(r gok.Readings) entity.EnergyReadings {
	return entity.EnergyReadings{Soc: r.Soc, BatteryW: r.BatteryW, PvW: r.PvW, GridImportW: r.GridImportW, LoadW: r.LoadW}
}

func alarm(a gok.Alarm) entity.EnergyAlarm {
	return entity.EnergyAlarm{
		Kind: a.Kind, Battery: a.Battery, Detail: a.Detail,
		StartedAt: a.StartedAt.UTC(), EndedAt: utcPtr(a.EndedAt), Active: a.Active,
	}
}

func points(in []gok.Point) []entity.EnergyPoint {
	out := make([]entity.EnergyPoint, 0, len(in))
	for _, p := range in {
		out = append(out, entity.EnergyPoint{
			Start: p.Start.UTC(), End: p.End.UTC(),
			PvW: p.PvW, LoadW: p.LoadW, BatteryW: p.BatteryW, GridImportW: p.GridImportW,
			SocEnd: p.SocEnd, Coverage: p.Coverage,
		})
	}
	return out
}

func figures(f gok.EnergyFigures) entity.EnergyFigures {
	return entity.EnergyFigures{
		PvWh:            kwh(f.PvKWh),
		LoadWh:          kwh(f.LoadKWh),
		ImportWh:        kwh(f.ImportKWh),
		ExportWh:        kwh(f.ExportKWh),
		ChargeWh:        kwh(f.ChargeKWh),
		DischargeWh:     kwh(f.DischargeKWh),
		GridChargeWh:    kwh(f.GridChargeKWh),
		SocMin:          f.SocMin,
		SocMax:          f.SocMax,
		SocEnd:          f.SocEnd,
		Minutes:         f.Minutes,
		ExpectedMinutes: f.ExpectedMinutes,
		Coverage:        f.Coverage,
	}
}

func kwh(v float64) float64 { return round1(v * 1000) }

func kwhPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	wh := kwh(*v)
	return &wh
}

func cents(eur float64) float64 { return round1(eur * 100) }

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func positive(v *float64) float64 {
	if v == nil || *v < 0 {
		return 0
	}
	return *v
}

func share(part, total float64) *float64 {
	v := math.Round(part/total*1000) / 1000
	return &v
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
