package entity

import "time"

// RoamingTariff is a price roaming partners are charged, as Nomadus holds it.
// It is served to anyone: nothing internal belongs here.
type RoamingTariff struct {
	Id       string `json:"id"`
	Currency string `json:"currency"`
	// PricePerKwh is in units of Currency (0.405 is 40.5 cents), without VAT.
	PricePerKwh float64 `json:"price_per_kwh"`
	// LastUpdated is null when Nomadus holds no date.
	LastUpdated *time.Time `json:"last_updated"`
}
