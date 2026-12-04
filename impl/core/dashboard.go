package core

import (
	"context"
	"evsys-back/entity"
	"time"
)

const (
	dashboardLoadWindow   = 12 * time.Hour
	dashboardLoadBucket   = 5 // minutes
	connectorAvailable    = "Available"
	connectorFaulted      = "Faulted"
	connectorUnavailable  = "Unavailable"
	connectorErrorNoError = "NoError"
)

// Dashboard returns the operator overview of one location, or of the whole
// network when locationId is empty. from and to bound the period totals; the
// load series always covers the last dashboardLoadWindow.
func (c *Core) Dashboard(ctx context.Context, user *entity.User, locationId string, from, to time.Time) (*entity.Dashboard, error) {
	if err := c.checkSubsystemAccess(user, subSystemReports); err != nil {
		return nil, err
	}
	if err := c.requirePowerUser(user); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	d := &entity.Dashboard{
		LocationId:  locationId,
		From:        from,
		To:          to,
		GeneratedAt: now,
	}

	chargePoints, err := c.repo.GetChargePoints(ctx, user.AccessLevel, "")
	if err != nil {
		return nil, err
	}
	inScope := make(map[string]bool, len(chargePoints))
	for _, cp := range chargePoints {
		if locationId != "" && cp.LocationId != locationId {
			continue
		}
		inScope[cp.Id] = true
		countChargePoint(d, cp)
	}

	sessions, err := c.repo.GetAllActiveTransactions(ctx, user.AccessLevel)
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		if !inScope[s.ChargePointId] {
			continue
		}
		d.ActiveSessions++
		d.PowerW += s.PowerRate
	}

	totals, err := c.reports.DashboardTotals(ctx, from, to, locationId)
	if err != nil {
		return nil, err
	}
	d.Transactions = totals.Transactions
	d.EnergyWh = totals.EnergyWh

	errorRows, err := c.repo.ErrorSummary(ctx, from, to, "")
	if err != nil {
		return nil, err
	}
	for _, e := range errorRows {
		if locationId != "" && !inScope[e.ChargePointId] {
			continue
		}
		d.Errors += e.Count
	}

	d.Load, err = c.reports.LocationLoad(ctx, now.Add(-dashboardLoadWindow), now, locationId, dashboardLoadBucket)
	if err != nil {
		return nil, err
	}
	if d.Load == nil {
		d.Load = []entity.LoadPoint{}
	}
	return d, nil
}

// countChargePoint adds an enabled charge point to the counters. Connector
// statuses are counted only while the charge point is online: an offline one
// keeps reporting whatever it said last.
func countChargePoint(d *entity.Dashboard, cp *entity.ChargePoint) {
	if !cp.IsEnabled {
		return
	}
	d.ChargePoints.Total++
	if !cp.IsOnline {
		d.ChargePoints.Offline++
		d.Problems++
		return
	}
	d.ChargePoints.Online++
	for _, conn := range cp.Connectors {
		if conn == nil {
			continue
		}
		d.Connectors.Total++
		switch {
		case conn.Status == connectorFaulted || (conn.ErrorCode != "" && conn.ErrorCode != connectorErrorNoError):
			d.Connectors.Faulted++
			d.Problems++
		case conn.Status == connectorUnavailable:
			d.Connectors.Unavailable++
		case conn.Status == connectorAvailable:
			d.Connectors.Available++
		default:
			d.Connectors.Occupied++
		}
	}
}
