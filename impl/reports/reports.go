package reports

import (
	"context"
	"evsys-back/entity"
	"evsys-back/internal/lib/sl"
	"log/slog"
	"time"
)

type Reports struct {
	repo Repository
	log  *slog.Logger
}

func New(repo Repository, log *slog.Logger) *Reports {
	if repo == nil {
		log.Error("reports init failed: nil repository")
		return nil
	}
	return &Reports{
		repo: repo,
		log:  log.With(sl.Module("impl.reports")),
	}
}

func (r *Reports) TotalsByMonth(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.String("userGroup", userGroup),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.TotalsByMonth(ctx, from, to, userGroup, chargePointIds)
	if err != nil {
		log.Error("totals by month failed", sl.Err(err))
		return []any{}, nil
	}
	if data == nil {
		log.Debug("totals by month: no data")
		return []any{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("totals by month")
	return data, nil
}

func (r *Reports) TotalsByUsers(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.String("userGroup", userGroup),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.TotalsByUsers(ctx, from, to, userGroup, chargePointIds)
	if err != nil {
		log.Error("totals by users failed", sl.Err(err))
		return []any{}, nil
	}
	if data == nil {
		log.Debug("totals by users: no data")
		return []any{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("totals by users")
	return data, nil
}

func (r *Reports) TotalsByCharger(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.String("userGroup", userGroup),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.TotalsByCharger(ctx, from, to, userGroup, chargePointIds)
	if err != nil {
		log.Error("totals by charger failed", sl.Err(err))
		return []any{}, nil
	}
	if data == nil {
		log.Debug("totals by charger: no data")
		return []any{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("totals by charger")
	return data, nil
}

func (r *Reports) TotalsByHour(ctx context.Context, from, to time.Time, userGroup string, chargePointIds []string) ([]any, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.String("userGroup", userGroup),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.TotalsByHour(ctx, from, to, userGroup, chargePointIds)
	if err != nil {
		log.Error("totals by hour failed", sl.Err(err))
		return []any{}, nil
	}
	if data == nil {
		log.Debug("totals by hour: no data")
		return []any{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("totals by hour")
	return data, nil
}

func (r *Reports) PowerStats(ctx context.Context, from, to time.Time, chargePointIds []string, userGroup, groupBy string) ([]*entity.PowerStats, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
		slog.String("userGroup", userGroup),
		slog.String("groupBy", groupBy),
	)
	data, err := r.repo.PowerStats(ctx, from, to, chargePointIds, userGroup, groupBy)
	if err != nil {
		log.Error("power stats failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		log.Debug("power stats: no data")
		return []*entity.PowerStats{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("power stats")
	return data, nil
}

func (r *Reports) StationUptime(ctx context.Context, from, to time.Time, chargePointIds []string) ([]*entity.StationUptime, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.StationUptime(ctx, from, to, chargePointIds)
	if err != nil {
		log.Error("station uptime failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		log.Debug("station uptime: no data")
		return []*entity.StationUptime{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("station uptime")
	return data, nil
}

func (r *Reports) StationStatus(ctx context.Context, chargePointIds []string) ([]*entity.StationStatus, error) {
	log := r.log.With(
		slog.Int("chargePoints", len(chargePointIds)),
		slog.Bool("scoped", chargePointIds != nil),
	)
	data, err := r.repo.StationStatus(ctx, chargePointIds)
	if err != nil {
		log.Error("station status failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		log.Debug("station status: no data")
		return []*entity.StationStatus{}, nil
	}
	log.With(
		slog.Int("count", len(data)),
	).Debug("station status")
	return data, nil
}

func (r *Reports) SiteConcurrency(ctx context.Context, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error) {
	log := r.log.With(
		slog.Time("from", from),
		slog.Time("to", to),
		slog.String("locationId", locationId),
		slog.Int("minSessions", minSessions),
	)
	data, err := r.repo.SiteConcurrency(ctx, from, to, locationId, minSessions, maxSegments)
	if err != nil {
		log.Error("site concurrency failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		log.Debug("site concurrency: no data")
		return []*entity.SiteConcurrency{}, nil
	}
	log.With(
		slog.Int("locations", len(data)),
	).Debug("site concurrency")
	return data, nil
}

func (r *Reports) DashboardTotals(ctx context.Context, from, to time.Time, locationId string) (*entity.DashboardTotals, error) {
	data, err := r.repo.DashboardTotals(ctx, from, to, locationId)
	if err != nil {
		r.log.With(
			slog.Time("from", from),
			slog.Time("to", to),
			slog.String("locationId", locationId),
		).Error("dashboard totals failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		return &entity.DashboardTotals{}, nil
	}
	return data, nil
}

func (r *Reports) LocationLoad(ctx context.Context, from, to time.Time, locationId string, bucketMinutes int) ([]entity.LoadPoint, error) {
	data, err := r.repo.LocationLoad(ctx, from, to, locationId, bucketMinutes)
	if err != nil {
		r.log.With(
			slog.Time("from", from),
			slog.Time("to", to),
			slog.String("locationId", locationId),
		).Error("location load failed", sl.Err(err))
		return nil, err
	}
	if data == nil {
		return []entity.LoadPoint{}, nil
	}
	return data, nil
}
