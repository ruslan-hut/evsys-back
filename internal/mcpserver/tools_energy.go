package mcpserver

import (
	"context"
	"evsys-back/entity"
)

// The energy tools read the gok sites (batteries, PV, grid) from gok-cs and
// put the EVSys charging of the site's locations next to them.

type siteInput struct {
	LocationId string `json:"location_id,omitempty" jsonschema:"EVSys location whose gok site to read"`
	Site       string `json:"site,omitempty" jsonschema:"instead of location_id: gok agent id or site name (as in energy_sites), for sites that serve no EVSys location"`
}

func (in siteInput) query() *entity.EnergyQuery {
	return &entity.EnergyQuery{LocationId: in.LocationId, Site: in.Site}
}

type sitePeriodInput struct {
	siteInput
	From string `json:"from,omitempty" jsonschema:"start, RFC 3339 or a date of the site's local calendar; default today 00:00 local. from without to means until the end of that local day"`
	To   string `json:"to,omitempty" jsonschema:"end, RFC 3339 or a local date (the whole day); default now"`
}

func (in sitePeriodInput) query() *entity.EnergyQuery {
	q := in.siteInput.query()
	q.From, q.To = in.From, in.To
	return q
}

const energyUnitsNote = "Power W: battery_w + discharge / − charge, grid_import_w + import / − export. Energy Wh, SoC %, times UTC. Site figures add the site's batteries up. Coverage is the share of minutes with data; energy is not extrapolated over gaps, so coverage below 1 means the figures are partial."

func (t *tools) energySites(ctx context.Context, user *entity.User, _ noInput) (any, error) {
	sites, err := t.core.EnergySites(ctx, user)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"count": len(sites),
		"rows":  sites,
		"note":  "A site is one gok agent with one or more batteries; locations are the EVSys locations it serves. Use location_id, or site (agent_id or name) for a site without locations.",
	}, nil
}

func (t *tools) siteEnergyNow(ctx context.Context, user *entity.User, in siteInput) (any, error) {
	now, err := t.core.EnergyNow(ctx, user, in.query())
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"now":  now,
		"note": energyUnitsNote + " fresh is false when the readings are over a minute old, the agent is offline or a battery is unreachable: then the figures are the last known. chargers are the EVSys sessions running at the site's locations and their power (null for a site without locations). soc of the site is the mean of its batteries.",
	}, nil
}

type siteReportInput struct {
	sitePeriodInput
	Bucket string `json:"bucket,omitempty" jsonschema:"15m, 1h or 1d (local days); default 1h up to three days, 1d beyond"`
}

func (t *tools) siteEnergyReport(ctx context.Context, user *entity.User, in siteReportInput) (any, error) {
	q := in.sitePeriodInput.query()
	q.Bucket = in.Bucket
	series, err := t.core.EnergySeries(ctx, user, q)
	if err != nil {
		return nil, err
	}
	summary, err := t.core.EnergySummary(ctx, user, q, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"site":      summary.Site,
		"from":      timestamp(summary.From),
		"to":        timestamp(summary.To),
		"bucket":    series.Bucket,
		"totals":    summary.Totals,
		"batteries": summary.Batteries,
		"chargers":  summary.Chargers,
		"points":    series.Points,
		"note": energyUnitsNote + " totals: pv, load (the site's consumption), grid import and export, battery charge and discharge; grid_charge_wh is the part of the charge taken while the site imported. points: mean powers per interval over the minutes with data, soc_end at the interval's end; chargers_w and chargers_wh are the EVSys charging in the interval. chargers.energy_wh is the charging energy inside the period, integrated from session power; sessions and sessions_energy_wh count the sessions that finished in it, by their meters. " +
			"Local days of the site: a 1d interval runs midnight to midnight local time (23 or 25 h on DST days).",
	}, nil
}

func (t *tools) siteEnergyBalance(ctx context.Context, user *entity.User, in sitePeriodInput) (any, error) {
	summary, err := t.core.EnergySummary(ctx, user, in.query(), true)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"site":     summary.Site,
		"from":     timestamp(summary.From),
		"to":       timestamp(summary.To),
		"chargers": summary.Chargers,
		"balance":  summary.Balance,
		"note": "An estimate of what covered the EVSys charging of the site's locations. Method: in every 15 minute interval each consumer of the site is taken to draw the same mix of sources - PV, battery discharge, grid import - in proportion to their mean powers; the charging energy of the interval is split by that mix and summed. " +
			"It cannot see inside an interval (a battery charging and discharging within 15 min nets out) nor which circuit feeds the chargers; with several batteries it uses their net power, so one charging while another discharges lowers the battery share. The charging energy is integrated from the sessions' reported power per minute, an estimate that can differ a little from their meters. unattributed_wh is charging in intervals without site data. Shares are of the attributed energy. Energy Wh. At most 31 days.",
	}
	if summary.BalanceNote != "" {
		out["balance_note"] = summary.BalanceNote
	}
	if summary.Chargers == nil {
		out["balance_note"] = "the site serves no EVSys location: there is no charging to split"
	}
	return out, nil
}

type batterySessionsInput struct {
	sitePeriodInput
	Limit  int `json:"limit,omitempty" jsonschema:"sessions per page, default 100, at most 500"`
	Offset int `json:"offset,omitempty" jsonschema:"sessions to skip, for the next page"`
}

func (t *tools) batterySessions(ctx context.Context, user *entity.User, in batterySessionsInput) (any, error) {
	q := in.sitePeriodInput.query()
	q.Limit, q.Offset = limit(in.Limit, 100, 500), max(in.Offset, 0)
	sessions, err := t.core.BatterySessions(ctx, user, q)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sessions": sessions,
		"note":     "Battery charge and discharge sessions that started in the period, newest first, with the mean electricity price (EUR/MWh) and the cost in cents of EUR: signed, a discharge is income (+), a charge an expense (−). summaries add them up per battery over the whole period; total is the number of sessions, page with limit and offset. Energy Wh, power W, SoC %.",
	}, nil
}
