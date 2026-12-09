package core

import (
	"context"
	"fmt"
	"slices"
)

// chargePointScope resolves the charge points a request is limited to. nil
// means no restriction. With a location, the result is its charge points, or
// only chargePointId if it belongs there; one that does not leaves an empty,
// non-nil set, which matches nothing.
func (c *Core) chargePointScope(ctx context.Context, chargePointId, locationId string) ([]string, error) {
	if locationId == "" {
		if chargePointId == "" {
			return nil, nil
		}
		return []string{chargePointId}, nil
	}
	ids, err := c.repo.LocationChargePointIds(ctx, locationId)
	if err != nil {
		return nil, fmt.Errorf("charge points of location %s: %w", locationId, err)
	}
	if chargePointId == "" {
		if ids == nil {
			return []string{}, nil
		}
		return ids, nil
	}
	if slices.Contains(ids, chargePointId) {
		return []string{chargePointId}, nil
	}
	return []string{}, nil
}
