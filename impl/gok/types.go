package gok

import "time"

// The answers of the gok-cs service API, as it sends them: powers in W
// (battery_w + discharge, grid_import_w + import), energy in kWh, SoC in %.

type Battery struct {
	Name        string   `json:"name"`
	Driver      string   `json:"driver"`
	Enabled     bool     `json:"enabled"`
	CapacityKWh *float64 `json:"capacity_kwh"`
}

type Site struct {
	AgentId          string     `json:"agent_id"`
	Name             string     `json:"name"`
	Timezone         string     `json:"timezone"`
	Online           bool       `json:"online"`
	TelemetryStalled bool       `json:"telemetry_stalled"`
	LastSeen         *time.Time `json:"last_seen"`
	Batteries        []Battery  `json:"batteries"`
	EVSysLocationIds []string   `json:"evsys_location_ids"`
}

type Readings struct {
	Soc         *float64 `json:"soc"`
	BatteryW    *float64 `json:"battery_w"`
	PvW         *float64 `json:"pv_w"`
	GridImportW *float64 `json:"grid_import_w"`
	LoadW       *float64 `json:"load_w"`
}

type SiteNow struct {
	Readings
	Fresh bool `json:"fresh"`
}

type BatteryNow struct {
	Battery string `json:"battery"`
	Readings
	DischargeableKWh *float64   `json:"dischargeable_kwh"`
	Mode             string     `json:"mode"`
	Status           string     `json:"status"`
	MeasuredAt       *time.Time `json:"measured_at"`
	Fresh            bool       `json:"fresh"`
}

type Alarm struct {
	Kind      string     `json:"kind"`
	Battery   string     `json:"battery"`
	Detail    string     `json:"detail"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Active    bool       `json:"active"`
}

type Now struct {
	AgentId          string       `json:"agent_id"`
	Timezone         string       `json:"timezone"`
	Online           bool         `json:"online"`
	TelemetryStalled bool         `json:"telemetry_stalled"`
	ServerTime       time.Time    `json:"server_time"`
	Site             SiteNow      `json:"site"`
	Batteries        []BatteryNow `json:"batteries"`
	Alarms           []Alarm      `json:"alarms"`
}

type Point struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	PvW         *float64  `json:"pv_w"`
	LoadW       *float64  `json:"load_w"`
	BatteryW    *float64  `json:"battery_w"`
	GridImportW *float64  `json:"grid_import_w"`
	SocEnd      *float64  `json:"soc_end"`
	Coverage    float64   `json:"coverage"`
}

type BatterySeries struct {
	Battery string  `json:"battery"`
	Points  []Point `json:"points"`
}

type Series struct {
	AgentId   string          `json:"agent_id"`
	Timezone  string          `json:"timezone"`
	Bucket    string          `json:"bucket"`
	From      time.Time       `json:"from"`
	To        time.Time       `json:"to"`
	Site      []Point         `json:"site"`
	Batteries []BatterySeries `json:"batteries"`
}

type EnergyFigures struct {
	PvKWh           float64  `json:"pv_kwh"`
	LoadKWh         float64  `json:"load_kwh"`
	ImportKWh       float64  `json:"import_kwh"`
	ExportKWh       float64  `json:"export_kwh"`
	ChargeKWh       float64  `json:"charge_kwh"`
	DischargeKWh    float64  `json:"discharge_kwh"`
	GridChargeKWh   float64  `json:"grid_charge_kwh"`
	SocMin          *float64 `json:"soc_min"`
	SocMax          *float64 `json:"soc_max"`
	SocEnd          *float64 `json:"soc_end"`
	Minutes         int      `json:"minutes"`
	ExpectedMinutes int      `json:"expected_minutes"`
	Coverage        float64  `json:"coverage"`
	DailyDays       int      `json:"daily_days"`
}

type BatteryEnergy struct {
	Battery string `json:"battery"`
	EnergyFigures
}

type Energy struct {
	AgentId   string          `json:"agent_id"`
	Timezone  string          `json:"timezone"`
	From      time.Time       `json:"from"`
	To        time.Time       `json:"to"`
	Site      EnergyFigures   `json:"site"`
	Batteries []BatteryEnergy `json:"batteries"`
}

type Session struct {
	Id              int64      `json:"id"`
	BatteryName     string     `json:"battery_name"`
	Type            string     `json:"type"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationSeconds float64    `json:"duration_seconds"`
	EnergyWh        float64    `json:"energy_wh"`
	AvgPowerW       float64    `json:"avg_power_w"`
	PeakPowerW      float64    `json:"peak_power_w"`
	SocStart        float64    `json:"soc_start"`
	SocEnd          float64    `json:"soc_end"`
	AvgPriceEurMWh  float64    `json:"avg_price_eur_mwh"`
	CostEur         float64    `json:"cost_eur"`
	Samples         int        `json:"samples"`
}

type SessionSummary struct {
	BatteryName       string  `json:"battery_name"`
	ChargeEnergyWh    float64 `json:"charge_energy_wh"`
	ChargeCostEur     float64 `json:"charge_cost_eur"`
	DischargeEnergyWh float64 `json:"discharge_energy_wh"`
	DischargeCostEur  float64 `json:"discharge_cost_eur"`
	NetCostEur        float64 `json:"net_cost_eur"`
	ActiveCharge      bool    `json:"active_charge"`
	ActiveDischarge   bool    `json:"active_discharge"`
}

type Sessions struct {
	AgentId   string           `json:"agent_id"`
	Timezone  string           `json:"timezone"`
	From      time.Time        `json:"from"`
	To        time.Time        `json:"to"`
	Summaries []SessionSummary `json:"summaries"`
	Sessions  []Session        `json:"sessions"`
	Total     int64            `json:"total"`
	Limit     int              `json:"limit"`
	Offset    int              `json:"offset"`
}
