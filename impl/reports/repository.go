package reports

import (
	"context"
	"evsys-back/entity"
	"time"
)

type Repository interface {
	TotalsByMonth(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)
	TotalsByUsers(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)
	TotalsByCharger(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)
	TotalsByHour(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error)

	// Power reports
	PowerStats(ctx context.Context, from, to time.Time, chargePointIds []string, userGroup, groupBy string) ([]*entity.PowerStats, error)

	// Station uptime reports
	StationUptime(ctx context.Context, from, to time.Time, chargePointIds []string) ([]*entity.StationUptime, error)
	StationStatus(ctx context.Context, chargePointIds []string) ([]*entity.StationStatus, error)

	// Site concurrency: when sessions overlapped at a location, what the load
	// balancer allowed them, and the peak the site actually supplied
	SiteConcurrency(ctx context.Context, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error)

	DashboardTotals(ctx context.Context, from, to time.Time, locationId string) (*entity.DashboardTotals, error)
	LocationLoad(ctx context.Context, from, to time.Time, locationId string, bucketMinutes int) ([]entity.LoadPoint, error)
}
