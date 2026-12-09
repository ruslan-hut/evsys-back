package entity

import "time"

// Energy of the sites: batteries, PV and grid as gok-cs measures them, next to
// the charging sessions of EVSys. Powers in W (battery_w + discharge, − charge;
// grid_import_w + import, − export), energy in Wh, SoC in %, money in cents of
// EUR, times in UTC. A measurement is null when there is no data for it.

// EnergyQuery names a site and a period. LocationId finds the site serving
// that EVSys location; Site takes a location id, a gok agent id or a site
// name, which reaches the sites that serve no location. From and To are RFC 3339 or dates of the site's
// local calendar.
type EnergyQuery struct {
	LocationId string
	Site       string
	From       string
	To         string
	Bucket     string
	Limit      int
	Offset     int
}

// EnergySiteRef says which site an answer is about.
// LocationIds are the EVSys locations the site serves: the charging figures
// of an answer cover all of them.
type EnergySiteRef struct {
	AgentId     string   `json:"agent_id"`
	Name        string   `json:"name"`
	LocationIds []string `json:"location_ids"`
	Timezone    string   `json:"timezone"`
}

type EnergyLocation struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

type EnergyBattery struct {
	Name       string   `json:"name"`
	Driver     string   `json:"driver"`
	Enabled    bool     `json:"enabled"`
	CapacityWh *float64 `json:"capacity_wh"`
}

// EnergySite is a gok site and the EVSys locations it serves.
type EnergySite struct {
	AgentId          string           `json:"agent_id"`
	Name             string           `json:"name"`
	Timezone         string           `json:"timezone"`
	Online           bool             `json:"online"`
	TelemetryStalled bool             `json:"telemetry_stalled"`
	LastSeen         *time.Time       `json:"last_seen"`
	Locations        []EnergyLocation `json:"locations"`
	Batteries        []EnergyBattery  `json:"batteries"`
}

type EnergyReadings struct {
	Soc         *float64 `json:"soc"`
	BatteryW    *float64 `json:"battery_w"`
	PvW         *float64 `json:"pv_w"`
	GridImportW *float64 `json:"grid_import_w"`
	LoadW       *float64 `json:"load_w"`
}

type EnergyBatteryNow struct {
	Battery string `json:"battery"`
	EnergyReadings
	DischargeableWh *float64   `json:"dischargeable_wh"`
	Mode            string     `json:"mode,omitempty"`
	Status          string     `json:"status,omitempty"`
	MeasuredAt      *time.Time `json:"measured_at"`
	Fresh           bool       `json:"fresh"`
}

// EnergyChargersNow is the EVSys side of a location now: sessions running and
// the power they draw, from the active transactions.
type EnergyChargersNow struct {
	Sessions int     `json:"sessions"`
	PowerW   float64 `json:"power_w"`
}

type EnergyAlarm struct {
	Kind      string     `json:"kind"`
	Battery   string     `json:"battery,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Active    bool       `json:"active"`
}

// EnergyNow is the state of a site now. Fresh is false when the readings are
// older than a minute, the agent is offline or a battery is unreachable.
type EnergyNow struct {
	Site             EnergySiteRef `json:"site"`
	Online           bool          `json:"online"`
	TelemetryStalled bool          `json:"telemetry_stalled"`
	Fresh            bool          `json:"fresh"`
	MeasuredAt       *time.Time    `json:"measured_at"`
	ServerTime       time.Time     `json:"server_time"`
	EnergyReadings
	// Chargers is null for a site that serves no EVSys location.
	Chargers  *EnergyChargersNow `json:"chargers"`
	Batteries []EnergyBatteryNow `json:"batteries"`
	Alarms    []EnergyAlarm      `json:"alarms"`
}

// EnergyPoint is one interval of a series: mean powers over the minutes with
// data, the SoC at its end, and the share of its minutes that had data.
// ChargersW is the mean power of the EVSys sessions over the whole interval
// and ChargersWh their energy in it; both null for a site without a location.
type EnergyPoint struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	PvW         *float64  `json:"pv_w"`
	LoadW       *float64  `json:"load_w"`
	BatteryW    *float64  `json:"battery_w"`
	GridImportW *float64  `json:"grid_import_w"`
	SocEnd      *float64  `json:"soc_end"`
	Coverage    float64   `json:"coverage"`
	ChargersW   *float64  `json:"chargers_w,omitempty"`
	ChargersWh  *float64  `json:"chargers_wh,omitempty"`
}

type EnergyBatterySeries struct {
	Battery string        `json:"battery"`
	Points  []EnergyPoint `json:"points"`
}

type EnergySeries struct {
	Site      EnergySiteRef         `json:"site"`
	Bucket    string                `json:"bucket"`
	From      time.Time             `json:"from"`
	To        time.Time             `json:"to"`
	Points    []EnergyPoint         `json:"points"`
	Batteries []EnergyBatterySeries `json:"batteries"`
}

// EnergyFigures are energy totals over a period. GridChargeWh is the part of
// the battery charge taken while the site imported. Coverage is the share of
// the period's minutes that had data; energy is not extrapolated over gaps.
type EnergyFigures struct {
	PvWh            float64  `json:"pv_wh"`
	LoadWh          float64  `json:"load_wh"`
	ImportWh        float64  `json:"import_wh"`
	ExportWh        float64  `json:"export_wh"`
	ChargeWh        float64  `json:"charge_wh"`
	DischargeWh     float64  `json:"discharge_wh"`
	GridChargeWh    float64  `json:"grid_charge_wh"`
	SocMin          *float64 `json:"soc_min,omitempty"`
	SocMax          *float64 `json:"soc_max,omitempty"`
	SocEnd          *float64 `json:"soc_end,omitempty"`
	Minutes         int      `json:"minutes"`
	ExpectedMinutes int      `json:"expected_minutes"`
	Coverage        float64  `json:"coverage"`
}

type EnergyBatteryFigures struct {
	Battery string `json:"battery"`
	EnergyFigures
}

// EnergyChargersPeriod is the EVSys side of a location over a period.
// EnergyWh is integrated from the sessions' power inside the period, so a
// session crossing its edges counts in part; Sessions and SessionsEnergyWh
// count the sessions that finished in it, by their meters.
type EnergyChargersPeriod struct {
	EnergyWh         float64 `json:"energy_wh"`
	Sessions         int     `json:"sessions"`
	SessionsEnergyWh int     `json:"sessions_energy_wh"`
}

// EnergyBalance splits the charging energy of a location by source. In each
// 15 minute interval every consumer of the site is taken to draw the same mix
// of sources: PV, battery discharge and grid import in proportion to their
// mean powers. UnattributedWh is charging energy in intervals without site
// data. Shares are of the attributed energy, null when there is none.
type EnergyBalance struct {
	ChargersWh     float64  `json:"chargers_wh"`
	FromPvWh       float64  `json:"from_pv_wh"`
	FromBatteryWh  float64  `json:"from_battery_wh"`
	FromGridWh     float64  `json:"from_grid_wh"`
	UnattributedWh float64  `json:"unattributed_wh"`
	PvShare        *float64 `json:"pv_share"`
	BatteryShare   *float64 `json:"battery_share"`
	GridShare      *float64 `json:"grid_share"`
}

type EnergySummary struct {
	Site      EnergySiteRef          `json:"site"`
	From      time.Time              `json:"from"`
	To        time.Time              `json:"to"`
	Totals    EnergyFigures          `json:"totals"`
	Batteries []EnergyBatteryFigures `json:"batteries"`
	// Chargers and Balance are null for a site without a location; Balance
	// also for a period longer than its limit, with BalanceNote saying so.
	Chargers    *EnergyChargersPeriod `json:"chargers"`
	Balance     *EnergyBalance        `json:"balance"`
	BalanceNote string                `json:"balance_note,omitempty"`
}

type BatterySession struct {
	Id              int64      `json:"id"`
	Battery         string     `json:"battery"`
	Type            string     `json:"type"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationMinutes float64    `json:"duration_min"`
	EnergyWh        float64    `json:"energy_wh"`
	AvgPowerW       float64    `json:"avg_power_w"`
	PeakPowerW      float64    `json:"peak_power_w"`
	SocStart        float64    `json:"soc_start"`
	SocEnd          float64    `json:"soc_end"`
	AvgPriceEurMWh  float64    `json:"avg_price_eur_mwh"`
	CostCents       float64    `json:"cost_cents"`
}

type BatterySessionSummary struct {
	Battery            string  `json:"battery"`
	ChargeWh           float64 `json:"charge_wh"`
	ChargeCostCents    float64 `json:"charge_cost_cents"`
	DischargeWh        float64 `json:"discharge_wh"`
	DischargeCostCents float64 `json:"discharge_cost_cents"`
	NetCostCents       float64 `json:"net_cost_cents"`
	ActiveCharge       bool    `json:"active_charge"`
	ActiveDischarge    bool    `json:"active_discharge"`
}

// BatterySessions are the charge and discharge sessions of a site's batteries
// that started in a period. Cost is signed: a discharge is income (+), a
// charge an expense (−).
type BatterySessions struct {
	Site      EnergySiteRef           `json:"site"`
	From      time.Time               `json:"from"`
	To        time.Time               `json:"to"`
	Summaries []BatterySessionSummary `json:"summaries"`
	Sessions  []BatterySession        `json:"sessions"`
	Total     int64                   `json:"total"`
	Limit     int                     `json:"limit"`
	Offset    int                     `json:"offset"`
}
