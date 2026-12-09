package report

import (
	"context"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// recordingReports keeps the charge point and location the last report was
// asked for.
type recordingReports struct {
	Reports
	chargePointId string
	locationId    string
}

func (r *recordingReports) MonthlyStats(_ context.Context, _ *entity.User, _, _ time.Time, _, loc string) ([]any, error) {
	r.locationId = loc
	return []any{}, nil
}

func (r *recordingReports) UsersStats(_ context.Context, _ *entity.User, _, _ time.Time, _, loc string) ([]any, error) {
	r.locationId = loc
	return []any{}, nil
}

func (r *recordingReports) ChargerStats(_ context.Context, _ *entity.User, _, _ time.Time, _, loc string) ([]any, error) {
	r.locationId = loc
	return []any{}, nil
}

func (r *recordingReports) ExportStats(_ context.Context, _ *entity.User, _, _ time.Time, _, loc string) ([]any, error) {
	r.locationId = loc
	return []any{}, nil
}

func (r *recordingReports) PowerStatsReport(_ context.Context, _ *entity.User, _, _ time.Time, cp, loc, _, _ string) ([]*entity.PowerStats, error) {
	r.chargePointId, r.locationId = cp, loc
	return []*entity.PowerStats{}, nil
}

func (r *recordingReports) StationUptimeReport(_ context.Context, _ *entity.User, _, _ time.Time, cp, loc string) ([]*entity.StationUptime, error) {
	r.chargePointId, r.locationId = cp, loc
	return []*entity.StationUptime{}, nil
}

func (r *recordingReports) StationStatusReport(_ context.Context, _ *entity.User, cp, loc string) ([]*entity.StationStatus, error) {
	r.chargePointId, r.locationId = cp, loc
	return []*entity.StationStatus{}, nil
}

func TestReportsReadLocation(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	const period = "from=2026-12-01&to=2026-12-09&group=default"

	endpoints := []struct {
		name         string
		handler      func(*slog.Logger, Reports) http.HandlerFunc
		query        string
		chargePoints bool
	}{
		{"month", MonthlyStatistics, period, false},
		{"user", UsersStatistics, period, false},
		{"charger", ChargerStatistics, period, false},
		{"export", ExportStatistics, period, false},
		{"power", PowerStatistics, period, true},
		{"uptime", StationUptimeStatistics, period, true},
		{"status", StationStatusStatistics, "", true},
	}
	params := []struct {
		name          string
		query         string
		chargePointId string
		locationId    string
	}{
		{"no location", "", "", ""},
		{"location", "location_id=loc1", "", "loc1"},
		{"empty location", "location_id=", "", ""},
		{"charge point and location", "charge_point_id=CP1&location_id=loc1", "CP1", "loc1"},
	}
	for _, ep := range endpoints {
		for _, p := range params {
			t.Run(ep.name+"/"+p.name, func(t *testing.T) {
				fake := &recordingReports{chargePointId: "untouched", locationId: "untouched"}
				req := httptest.NewRequest(http.MethodGet, "/?"+ep.query+"&"+p.query, nil)
				req = req.WithContext(cont.PutUser(req.Context(), &entity.User{Username: "op", Role: "operator"}))
				rec := httptest.NewRecorder()

				ep.handler(logger, fake).ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}
				if fake.locationId != p.locationId {
					t.Errorf("location: got %q, want %q", fake.locationId, p.locationId)
				}
				if ep.chargePoints && fake.chargePointId != p.chargePointId {
					t.Errorf("charge point: got %q, want %q", fake.chargePointId, p.chargePointId)
				}
			})
		}
	}
}
