package core

import (
	"context"
	"evsys-back/entity"
)

// NomadusClient reads the roaming tariffs; implemented by impl/nomadus.
type NomadusClient interface {
	Tariffs(ctx context.Context) ([]entity.RoamingTariff, error)
}

// SetNomadus connects the roaming tariffs of Nomadus.
func (c *Core) SetNomadus(n NomadusClient) {
	c.nomadus = n
}

// RoamingTariffs returns the prices for roaming partners. They are public:
// no user is asked for.
func (c *Core) RoamingTariffs(ctx context.Context) ([]entity.RoamingTariff, error) {
	if c.nomadus == nil {
		return nil, entity.ErrRoamingNotConfigured
	}
	return c.nomadus.Tariffs(ctx)
}
