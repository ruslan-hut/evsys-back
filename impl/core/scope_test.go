package core

import (
	"context"
	"evsys-back/entity"
	"reflect"
	"testing"
	"time"
)

// scopeRepo knows two locations; every query it answers records the charge
// points it was limited to.
type scopeRepo struct {
	Repository
	txFilter  *entity.TransactionFilter
	logFilter *entity.LogFilter
	lookups   int
}

func (r *scopeRepo) LocationChargePointIds(_ context.Context, locationId string) ([]string, error) {
	r.lookups++
	switch locationId {
	case "loc1":
		return []string{"CP1", "CP2"}, nil
	case "loc2":
		return []string{"CP3"}, nil
	}
	return []string{}, nil
}

func (r *scopeRepo) GetFilteredTransactions(_ context.Context, f *entity.TransactionFilter) ([]*entity.Transaction, error) {
	r.txFilter = f
	return nil, nil
}

func (r *scopeRepo) ReadLog(_ context.Context, _ string, f *entity.LogFilter) (any, error) {
	r.logFilter = f
	return nil, nil
}

type scopeReports struct {
	Reports
	ids []string
}

func (r *scopeReports) TotalsByMonth(_ context.Context, _, _ time.Time, _ string, ids []string) ([]any, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) TotalsByUsers(_ context.Context, _, _ time.Time, _ string, ids []string) ([]any, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) TotalsByCharger(_ context.Context, _, _ time.Time, _ string, ids []string) ([]any, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) TotalsByHour(_ context.Context, _, _ time.Time, _ string, ids []string) ([]any, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) PowerStats(_ context.Context, _, _ time.Time, ids []string, _, _ string) ([]*entity.PowerStats, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) StationUptime(_ context.Context, _, _ time.Time, ids []string) ([]*entity.StationUptime, error) {
	r.ids = ids
	return nil, nil
}

func (r *scopeReports) StationStatus(_ context.Context, ids []string) ([]*entity.StationStatus, error) {
	r.ids = ids
	return nil, nil
}

type allowAuth struct{ Authenticator }

func (allowAuth) HasAccess(*entity.User, string) error { return nil }

func scopeCore() (*Core, *scopeRepo, *scopeReports) {
	repo := &scopeRepo{}
	reports := &scopeReports{}
	c := New(newTestLogger(), repo)
	c.SetAuth(allowAuth{})
	c.SetReports(reports)
	return c, repo, reports
}

// The cases every location-aware endpoint shares. nil is no restriction; an
// empty set is a restriction that matches nothing.
var scopeCases = []struct {
	name          string
	chargePointId string
	locationId    string
	want          []string
}{
	{"neither", "", "", nil},
	{"charge point only", "CP3", "", []string{"CP3"}},
	{"location", "", "loc1", []string{"CP1", "CP2"}},
	{"location with one charge point", "", "loc2", []string{"CP3"}},
	{"unknown location", "", "nope", []string{}},
	{"charge point in the location", "CP2", "loc1", []string{"CP2"}},
	{"charge point outside the location", "CP3", "loc1", []string{}},
}

func sameScope(got, want []string) bool {
	if (got == nil) != (want == nil) {
		return false
	}
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

func TestChargePointScope(t *testing.T) {
	c, _, _ := scopeCore()
	for _, tt := range scopeCases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.chargePointScope(context.Background(), tt.chargePointId, tt.locationId)
			if err != nil {
				t.Fatal(err)
			}
			if !sameScope(got, tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

// Each report passes the resolved scope down. The totals reports take no
// charge point, so only the location cases apply to them.
func TestReportsPassScope(t *testing.T) {
	ctx := context.Background()
	user := &entity.User{Role: "admin"}
	from, to := time.Now().Add(-time.Hour), time.Now()

	reports := []struct {
		name         string
		chargePoints bool
		call         func(c *Core, cp, loc string) error
	}{
		{"month", false, func(c *Core, _, loc string) error {
			_, err := c.MonthlyStats(ctx, user, from, to, "default", loc)
			return err
		}},
		{"user", false, func(c *Core, _, loc string) error {
			_, err := c.UsersStats(ctx, user, from, to, "default", loc)
			return err
		}},
		{"charger", false, func(c *Core, _, loc string) error {
			_, err := c.ChargerStats(ctx, user, from, to, "default", loc)
			return err
		}},
		{"export", false, func(c *Core, _, loc string) error {
			_, err := c.ExportStats(ctx, user, from, to, "default", loc)
			return err
		}},
		{"power", true, func(c *Core, cp, loc string) error {
			_, err := c.PowerStatsReport(ctx, user, from, to, cp, loc, "", "charger")
			return err
		}},
		{"uptime", true, func(c *Core, cp, loc string) error {
			_, err := c.StationUptimeReport(ctx, user, from, to, cp, loc)
			return err
		}},
		{"status", true, func(c *Core, cp, loc string) error {
			_, err := c.StationStatusReport(ctx, user, cp, loc)
			return err
		}},
	}
	for _, rep := range reports {
		for _, tt := range scopeCases {
			if tt.chargePointId != "" && !rep.chargePoints {
				continue
			}
			t.Run(rep.name+"/"+tt.name, func(t *testing.T) {
				c, _, fake := scopeCore()
				fake.ids = []string{"untouched"}
				if err := rep.call(c, tt.chargePointId, tt.locationId); err != nil {
					t.Fatal(err)
				}
				if !sameScope(fake.ids, tt.want) {
					t.Errorf("got %#v, want %#v", fake.ids, tt.want)
				}
			})
		}
	}
}

// Without a location the transaction and log filters reach the database as
// they came, so the charge point keeps its old equality filter.
func TestFiltersResolveLocation(t *testing.T) {
	ctx := context.Background()
	admin := &entity.User{Role: "admin"}
	for _, tt := range scopeCases {
		want := tt.want
		if tt.locationId == "" {
			want = nil
		}
		t.Run("transactions/"+tt.name, func(t *testing.T) {
			c, repo, _ := scopeCore()
			filter := &entity.TransactionFilter{ChargePointId: tt.chargePointId, LocationId: tt.locationId}
			if _, err := c.GetFilteredTransactions(ctx, admin, filter); err != nil {
				t.Fatal(err)
			}
			if !sameScope(repo.txFilter.ChargePointIds, want) {
				t.Errorf("got %#v, want %#v", repo.txFilter.ChargePointIds, want)
			}
			if repo.txFilter.ChargePointId != tt.chargePointId {
				t.Errorf("charge point changed to %q", repo.txFilter.ChargePointId)
			}
		})
		for _, name := range []string{"sys", "errors"} {
			t.Run("log/"+name+"/"+tt.name, func(t *testing.T) {
				c, repo, _ := scopeCore()
				filter := &entity.LogFilter{ChargePointId: tt.chargePointId, LocationId: tt.locationId}
				if _, err := c.GetLog(ctx, name, filter); err != nil {
					t.Fatal(err)
				}
				if !sameScope(repo.logFilter.ChargePointIds, want) {
					t.Errorf("got %#v, want %#v", repo.logFilter.ChargePointIds, want)
				}
			})
		}
	}
	// the backend and payment logs have no charge point: no lookup, no scope
	for _, name := range []string{"back", "pay"} {
		t.Run("log/"+name+"/ignores location", func(t *testing.T) {
			c, repo, _ := scopeCore()
			if _, err := c.GetLog(ctx, name, &entity.LogFilter{LocationId: "loc1"}); err != nil {
				t.Fatal(err)
			}
			if repo.lookups != 0 || repo.logFilter.ChargePointIds != nil {
				t.Errorf("lookups %d, scope %#v", repo.lookups, repo.logFilter.ChargePointIds)
			}
		})
	}
}
