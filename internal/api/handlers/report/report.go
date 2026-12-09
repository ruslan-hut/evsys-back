package report

import (
	"context"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
	"evsys-back/internal/lib/api/request"
	"evsys-back/internal/lib/api/web"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

type Reports interface {
	MonthlyStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error)
	UsersStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error)
	ChargerStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error)
	ExportStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error)
	PowerStatsReport(ctx context.Context, user *entity.User, from, to time.Time, chargePointId, locationId, userGroup, groupBy string) ([]*entity.PowerStats, error)
	StationUptimeReport(ctx context.Context, user *entity.User, from, to time.Time, chargePointId, locationId string) ([]*entity.StationUptime, error)
	StationStatusReport(ctx context.Context, user *entity.User, chargePointId, locationId string) ([]*entity.StationStatus, error)
	SiteConcurrencyReport(ctx context.Context, user *entity.User, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error)
	Dashboard(ctx context.Context, user *entity.User, locationId string, from, to time.Time, bucketMinutes int) (*entity.Dashboard, error)
}

func reportLog(logger *slog.Logger, r *http.Request, user *entity.User) *slog.Logger {
	return web.Log(r.Context(), logger, "handlers.report",
		slog.String("author", user.Username),
		slog.String("role", user.Role),
		slog.Int("access_level", user.AccessLevel),
	)
}

func wrongParameter(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	web.FailCode(w, r, log, 400, 400, "Invalid parameter", err)
}

// rangeParams reads the from/to/group query parameters common to the
// statistics endpoints, returning false (after rendering an error) on failure.
// location_id, read by the callers, is optional everywhere: without it the
// whole network is reported.
func rangeParams(w http.ResponseWriter, r *http.Request, log *slog.Logger) (time.Time, time.Time, string, bool) {
	from, err := request.GetDate(r, "from")
	if err != nil {
		wrongParameter(w, r, log, err)
		return time.Time{}, time.Time{}, "", false
	}
	to, err := request.GetDate(r, "to")
	if err != nil {
		wrongParameter(w, r, log, err)
		return time.Time{}, time.Time{}, "", false
	}
	group, err := request.GetString(r, "group")
	if err != nil {
		wrongParameter(w, r, log, err)
		return time.Time{}, time.Time{}, "", false
	}
	return from, to, group, true
}

func MonthlyStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, to, group, ok := rangeParams(w, r, log)
		if !ok {
			return
		}
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.Time("from", from), slog.Time("to", to), slog.String("group", group), slog.String("location_id", locationId))

		data, err := handler.MonthlyStats(ctx, user, from, to, group, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "monthly report", data)
	}
}

func UsersStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, to, group, ok := rangeParams(w, r, log)
		if !ok {
			return
		}
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.Time("from", from), slog.Time("to", to), slog.String("group", group), slog.String("location_id", locationId))

		data, err := handler.UsersStats(ctx, user, from, to, group, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "users report", data)
	}
}

func ChargerStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, to, group, ok := rangeParams(w, r, log)
		if !ok {
			return
		}
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.Time("from", from), slog.Time("to", to), slog.String("group", group), slog.String("location_id", locationId))

		data, err := handler.ChargerStats(ctx, user, from, to, group, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "charger report", data)
	}
}

func ExportStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, to, group, ok := rangeParams(w, r, log)
		if !ok {
			return
		}
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.Time("from", from), slog.Time("to", to), slog.String("group", group), slog.String("location_id", locationId))

		data, err := handler.ExportStats(ctx, user, from, to, group, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "export report", data)
	}
}

// PowerStatistics reports power drawn from the meter values of finished
// sessions. Unlike the totals endpoints, `group` is optional here: omitting it
// reports the whole fleet rather than defaulting to a group, so production
// figures do not quietly exclude sessions with no user attached.
func PowerStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, err := request.GetDate(r, "from")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		to, err := request.GetDate(r, "to")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		if to.Before(from) {
			wrongParameter(w, r, log, fmt.Errorf("'to' must be after 'from'"))
			return
		}

		groupBy := r.URL.Query().Get("group_by")
		if _, ok := entity.PowerGroupingFromString(groupBy); !ok {
			wrongParameter(w, r, log, fmt.Errorf("group_by=%s: expected charger, session, hour or day", groupBy))
			return
		}

		chargePointId := r.URL.Query().Get("charge_point_id")
		locationId := r.URL.Query().Get("location_id")
		userGroup := r.URL.Query().Get("group")
		log = log.With(
			slog.Time("from", from),
			slog.Time("to", to),
			slog.String("charge_point_id", chargePointId),
			slog.String("location_id", locationId),
			slog.String("group", userGroup),
			slog.String("group_by", groupBy),
		)

		data, err := handler.PowerStatsReport(ctx, user, from, to, chargePointId, locationId, userGroup, groupBy)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "power report", data)
	}
}

func StationUptimeStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, err := request.GetDate(r, "from")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		to, err := request.GetDate(r, "to")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		if to.Before(from) {
			wrongParameter(w, r, log, fmt.Errorf("'to' must be after 'from'"))
			return
		}

		chargePointId := r.URL.Query().Get("charge_point_id")
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.Time("from", from), slog.Time("to", to),
			slog.String("charge_point_id", chargePointId), slog.String("location_id", locationId))

		data, err := handler.StationUptimeReport(ctx, user, from, to, chargePointId, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}

		// Convert to JSON-friendly format
		result := make([]entity.StationUptimeJSON, len(data))
		for i, s := range data {
			result[i] = s.ToJSON()
		}
		web.OK(w, r, log, "station uptime report", result)
	}
}

func StationStatusStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		chargePointId := r.URL.Query().Get("charge_point_id")
		locationId := r.URL.Query().Get("location_id")
		log = log.With(slog.String("charge_point_id", chargePointId), slog.String("location_id", locationId))

		data, err := handler.StationStatusReport(ctx, user, chargePointId, locationId)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}

		// Convert to JSON-friendly format
		result := make([]entity.StationStatusJSON, len(data))
		for i, s := range data {
			result[i] = s.ToJSON()
		}
		web.OK(w, r, log, "station status report", result)
	}
}

const (
	// defaultMinSessions returns only the segments where sessions overlapped,
	// which is what the report is usually asked for. min_sessions=1 widens it to
	// the whole timeline, including the stretches with a single car.
	defaultMinSessions = 2
	// maxConcurrencySegments bounds the response. A segment boundary is a
	// session start or stop, so a busy site over a long window can produce
	// thousands; the summary figures are computed before the cut and stay exact.
	maxConcurrencySegments = 2000
)

// SiteConcurrencyStatistics reports, per location, when charging sessions
// overlapped, the amperage the load balancer assigned them, and the highest
// load the site actually supplied.
//
// Query: from, to (required), location_id, min_sessions.
func SiteConcurrencyStatistics(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, err := request.GetDate(r, "from")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		to, err := request.GetDate(r, "to")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		if !to.After(from) {
			wrongParameter(w, r, log, fmt.Errorf("'to' must be after 'from'"))
			return
		}

		minSessions := defaultMinSessions
		if raw := r.URL.Query().Get("min_sessions"); raw != "" {
			n, convErr := strconv.Atoi(raw)
			if convErr != nil || n < 1 {
				wrongParameter(w, r, log, fmt.Errorf("min_sessions=%s: expected a positive integer", raw))
				return
			}
			minSessions = n
		}

		locationId := r.URL.Query().Get("location_id")
		log = log.With(
			slog.Time("from", from),
			slog.Time("to", to),
			slog.String("location_id", locationId),
			slog.Int("min_sessions", minSessions),
		)

		data, err := handler.SiteConcurrencyReport(ctx, user, from, to, locationId, minSessions, maxConcurrencySegments)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get report data", err)
			return
		}
		web.OK(w, r, log, "site concurrency report", data)
	}
}

// Dashboard serves the operator overview: current state of the charge points
// and sessions, totals over [from, to], and the load of the last hours.
// location_id is optional; without it the whole network is reported.
// bucket_minutes is optional; with it the load covers [from, to] instead of
// the last 12 hours.
func Dashboard(logger *slog.Logger, handler Reports) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		log := reportLog(logger, r, user)

		from, err := request.GetDate(r, "from")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		to, err := request.GetDate(r, "to")
		if err != nil {
			wrongParameter(w, r, log, err)
			return
		}
		if !to.After(from) {
			wrongParameter(w, r, log, fmt.Errorf("'to' must be after 'from'"))
			return
		}
		bucketMinutes := 0
		if raw := r.URL.Query().Get("bucket_minutes"); raw != "" {
			n, convErr := strconv.Atoi(raw)
			if convErr != nil || n < 1 {
				wrongParameter(w, r, log, fmt.Errorf("bucket_minutes=%s: expected a positive integer", raw))
				return
			}
			bucketMinutes = n
		}
		locationId := r.URL.Query().Get("location_id")
		log = log.With(
			slog.Time("from", from),
			slog.Time("to", to),
			slog.String("location_id", locationId),
			slog.Int("bucket_minutes", bucketMinutes),
		)

		data, err := handler.Dashboard(ctx, user, locationId, from, to, bucketMinutes)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to get dashboard data", err)
			return
		}
		web.OK(w, r, log, "dashboard", data)
	}
}
