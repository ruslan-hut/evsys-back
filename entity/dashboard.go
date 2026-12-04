package entity

import "time"

// Dashboard is the operator overview of one location, or of the whole network
// when LocationId is empty: what is happening now, the totals of a period, and
// the site load over the last hours.
type Dashboard struct {
	LocationId  string    `json:"location_id,omitempty"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	GeneratedAt time.Time `json:"generated_at"`

	ChargePoints DashboardChargePoints `json:"charge_points"`
	Connectors   DashboardConnectors   `json:"connectors"`

	// ActiveSessions counts running transactions; PowerW sums the power they
	// last reported, which is the load of the site right now.
	ActiveSessions int `json:"active_sessions"`
	PowerW         int `json:"power_w"`

	// Transactions and EnergyWh cover sessions finished within [From, To], the
	// same rule the statistics reports use.
	Transactions int `json:"transactions"`
	EnergyWh     int `json:"energy_wh"`

	// Errors counts connector error records within [From, To]; Problems counts
	// what is wrong now: enabled charge points offline and faulted connectors.
	Errors   int `json:"errors"`
	Problems int `json:"problems"`

	// Load is the site draw from LoadFrom to To in buckets of
	// LoadBucketMinutes, oldest first. Buckets with no charging are absent,
	// not zero. Unless the request asked for a bucket size, the window is the
	// last 12 hours in 5 minute buckets.
	Load              []LoadPoint `json:"load"`
	LoadFrom          time.Time   `json:"load_from"`
	LoadBucketMinutes int         `json:"load_bucket_minutes"`
}

// DashboardChargePoints counts enabled charge points only: a disabled one is
// out of service on purpose and is neither online nor missing.
type DashboardChargePoints struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
}

// DashboardConnectors counts connectors of online enabled charge points by the
// status they reported. The status of an offline charge point is stale.
type DashboardConnectors struct {
	Total       int `json:"total"`
	Available   int `json:"available"`
	Occupied    int `json:"occupied"`
	Faulted     int `json:"faulted"`
	Unavailable int `json:"unavailable"`
}

// DashboardTotals is what the transactions aggregation returns for a period.
type DashboardTotals struct {
	Transactions int `bson:"transactions"`
	EnergyWh     int `bson:"energy_wh"`
}

// LoadPoint is the concurrent draw of a site in one time bucket. PowerW is the
// mean over the whole bucket, idle minutes included; MaxPowerW the highest
// minute in it.
type LoadPoint struct {
	Time      time.Time `json:"time" bson:"time"`
	PowerW    float64   `json:"power_w" bson:"power_w"`
	MaxPowerW float64   `json:"max_power_w" bson:"max_power_w"`
}
