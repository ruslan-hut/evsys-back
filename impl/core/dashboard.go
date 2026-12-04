package core

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"time"
)

const (
	dashboardLoadWindow   = 12 * time.Hour
	dashboardLoadBucket   = 5 // minutes
	dashboardMaxBucket    = 24 * 60
	dashboardMaxBuckets   = 2000
	connectorAvailable    = "Available"
	connectorFaulted      = "Faulted"
	connectorUnavailable  = "Unavailable"
	connectorErrorNoError = "NoError"
)

// Dashboard returns the operator overview of one location, or of the whole
// network when locationId is empty. from and to bound the period totals. With
// bucketMinutes the load series covers the same period in buckets of that
// size; with zero it covers the last dashboardLoadWindow in
// dashboardLoadBucket minute buckets.
func (c *Core) Dashboard(ctx context.Context, user *entity.User, locationId string, from, to time.Time, bucketMinutes int) (*entity.Dashboard, error) {
	if err := c.checkSubsystemAccess(user, subSystemReports); err != nil {
		return nil, err
	}
	if err := c.requirePowerUser(user); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	loadFrom, loadTo, bucket, err := dashboardLoadWindowFor(from, to, bucketMinutes, now)
	if err != nil {
		return nil, err
	}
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

	d.LoadFrom = loadFrom
	d.LoadBucketMinutes = bucket
	d.Load, err = c.reports.LocationLoad(ctx, loadFrom, loadTo, locationId, bucket)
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

// dashboardLoadWindowFor picks the window and bucket of the load series. A
// requested bucket must divide a day into whole buckets and keep the series to
// dashboardMaxBuckets points.
func dashboardLoadWindowFor(from, to time.Time, bucketMinutes int, now time.Time) (time.Time, time.Time, int, error) {
	if bucketMinutes == 0 {
		return now.Add(-dashboardLoadWindow), now, dashboardLoadBucket, nil
	}
	if bucketMinutes < 0 || bucketMinutes > dashboardMaxBucket || dashboardMaxBucket%bucketMinutes != 0 {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("bucket of %d minutes: must divide a day", bucketMinutes)
	}
	if to.After(now) {
		to = now
	}
	if buckets := to.Sub(from).Minutes() / float64(bucketMinutes); buckets > dashboardMaxBuckets {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("%.0f buckets of %d minutes: at most %d", buckets, bucketMinutes, dashboardMaxBuckets)
	}
	return from, to, bucketMinutes, nil
}
