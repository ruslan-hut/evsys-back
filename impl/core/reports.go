package core

import (
	"context"
	"evsys-back/entity"
	"time"
)

type Reports interface {
	TotalsByMonth(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)
	TotalsByUsers(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)
	TotalsByCharger(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)

	TotalsByHour(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)

	// Power reports
	PowerStats(ctx context.Context, from, to time.Time, chargePointIds []string, userGroup, groupBy string) ([]*entity.PowerStats, error)

	// Station uptime reports
	StationUptime(ctx context.Context, from, to time.Time, chargePointIds []string) ([]*entity.StationUptime, error)
	StationStatus(ctx context.Context, chargePointIds []string) ([]*entity.StationStatus, error)

	// Site concurrency reports
	SiteConcurrency(ctx context.Context, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error)

	// Dashboard: period totals and the site load series
	DashboardTotals(ctx context.Context, from, to time.Time, locationId string) (*entity.DashboardTotals, error)
	LocationLoad(ctx context.Context, from, to time.Time, locationId string, bucketMinutes int) ([]entity.LoadPoint, error)
}
