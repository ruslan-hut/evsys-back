package database

import (
	"context"
	"evsys-back/entity"
	"math"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

// The scopes the location filter produces: nil is the whole network (the
// request without location_id), an empty set a location with nothing in it
// or a charge point outside the location.
var (
	scopeAll    []string
	scopeLoc1   = []string{"PE00001", "PE00002", "PE00003"}
	scopeLoc2   = []string{"WB1"}
	scopeOne    = []string{"PE00002"}
	scopeNone   = []string{}
	scopeLoc1In = []string{"PE00001", "PE00002", "PE00003", "OFF1"}
)

// seedScope is seedSite with users, tags and enabled flags: one session per
// charge point, each delivering 1000 Wh to a user of the default group.
func seedScope(t *testing.T, m *MongoDB) {
	t.Helper()
	seed(t, m, collectionChargePoints,
		bson.M{"charge_point_id": "PE00001", "location_id": "loc1", "is_enabled": true},
		bson.M{"charge_point_id": "PE00002", "location_id": "loc1", "is_enabled": true},
		bson.M{"charge_point_id": "PE00003", "location_id": "loc1", "is_enabled": true},
		bson.M{"charge_point_id": "OFF1", "location_id": "loc1", "is_enabled": false},
		bson.M{"charge_point_id": "WB1", "location_id": "loc2", "is_enabled": true},
		bson.M{"charge_point_id": "ORPHAN", "is_enabled": true},
	)
	seed(t, m, collectionUsers, bson.M{"user_id": "u1", "name": "Ana", "group": "default"})
	seed(t, m, collectionUserTags, bson.M{"id_tag": "TAG1", "user_id": "u1"})

	var txs, sys, errs []any
	for i, cp := range []string{"PE00001", "PE00002", "PE00003", "WB1", "ORPHAN"} {
		doc := tx(i+1, cp, 1, 0, 0, 30, sample(7000, mm(10)))
		doc["id_tag"] = "TAG1"
		txs = append(txs, doc)
		sys = append(sys, bson.M{"charge_point_id": cp, "text": "registered", "feature": "BootNotification", "timestamp": mm(-30)})
		errs = append(errs, bson.M{"charge_point_id": cp, "error_code": "GroundFailure", "timestamp": mm(5)})
	}
	seed(t, m, collectionTransactions, txs...)
	seed(t, m, collectionSysLog, sys...)
	seed(t, m, collectionErrorLog, errs...)
	seed(t, m, collectionBackLog,
		bson.M{"text": "started", "level": "info", "timestamp": mm(1)},
		bson.M{"text": "stopped", "level": "info", "timestamp": mm(2)},
	)
}

var scopeCases = []struct {
	name  string
	scope []string
	want  []string
}{
	{"whole network", scopeAll, []string{"ORPHAN", "PE00001", "PE00002", "PE00003", "WB1"}},
	{"location", scopeLoc1, []string{"PE00001", "PE00002", "PE00003"}},
	{"other location", scopeLoc2, []string{"WB1"}},
	{"one charge point", scopeOne, []string{"PE00002"}},
	{"nothing", scopeNone, nil},
}

func sorted(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func checkIds(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(sorted(got), sorted(want)) {
		t.Errorf("got %v, want %v", sorted(got), sorted(want))
	}
}

func TestLocationChargePointIds(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	tests := []struct {
		location string
		want     []string
	}{
		{"loc1", scopeLoc1In},
		{"loc2", scopeLoc2},
		{"nope", nil},
	}
	for _, tt := range tests {
		t.Run(tt.location, func(t *testing.T) {
			got, err := m.LocationChargePointIds(context.Background(), tt.location)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("nil result: a location with no charge points must restrict to nothing")
			}
			checkIds(t, got, tt.want)
		})
	}
}

func TestTotalsScope(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	ctx := context.Background()
	from, to := mm(-60), mm(60)

	lineCount := func(rows []any) int {
		n := 0
		for _, r := range rows {
			n += int(r.(*ReportLine).Count)
		}
		return n
	}
	reports := []struct {
		name     string
		sessions func(ids []string) (int, error)
	}{
		{"month", func(ids []string) (int, error) {
			rows, err := m.TotalsByMonth(ctx, from, to, "default", ids)
			return lineCount(rows), err
		}},
		{"user", func(ids []string) (int, error) {
			rows, err := m.TotalsByUsers(ctx, from, to, "default", ids)
			return lineCount(rows), err
		}},
		{"charger", func(ids []string) (int, error) {
			rows, err := m.TotalsByCharger(ctx, from, to, "default", ids)
			return lineCount(rows), err
		}},
		{"export", func(ids []string) (int, error) {
			rows, err := m.TotalsByHour(ctx, from, to, "default", ids)
			kwh := 0.0
			for _, r := range rows {
				kwh += r.(bson.M)["consumed"].(float64)
			}
			return int(math.Round(kwh)), err
		}},
	}
	for _, rep := range reports {
		for _, tt := range scopeCases {
			t.Run(rep.name+"/"+tt.name, func(t *testing.T) {
				got, err := rep.sessions(tt.scope)
				if err != nil {
					t.Fatal(err)
				}
				if got != len(tt.want) {
					t.Errorf("got %d sessions, want %d", got, len(tt.want))
				}
			})
		}
	}

	t.Run("charger/rows", func(t *testing.T) {
		rows, err := m.TotalsByCharger(ctx, from, to, "default", scopeLoc1)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.(*ReportLine).User)
		}
		checkIds(t, got, scopeLoc1)
	})
}

func TestPowerStatsScope(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	for _, groupBy := range []string{"charger", "session", "hour", "day"} {
		for _, tt := range scopeCases {
			t.Run(groupBy+"/"+tt.name, func(t *testing.T) {
				rows, err := m.PowerStats(context.Background(), mm(-60), mm(60), tt.scope, "", groupBy)
				if err != nil {
					t.Fatal(err)
				}
				sessions := 0
				for _, r := range rows {
					sessions += int(r.Sessions)
				}
				if sessions != len(tt.want) {
					t.Errorf("got %d sessions, want %d", sessions, len(tt.want))
				}
				if groupBy == "charger" {
					var got []string
					for _, r := range rows {
						got = append(got, r.ChargePointId)
					}
					checkIds(t, got, tt.want)
				}
			})
		}
	}
}

func TestStationReportsScope(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	ctx := context.Background()
	cases := append(scopeCases[:len(scopeCases):len(scopeCases)],
		// a disabled charge point of the location stays out, as without one
		struct {
			name  string
			scope []string
			want  []string
		}{"location with a disabled charge point", scopeLoc1In, scopeLoc1})
	for _, tt := range cases {
		t.Run("uptime/"+tt.name, func(t *testing.T) {
			rows, err := m.StationUptime(ctx, mm(-60), mm(60), tt.scope)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, r.ChargePointId)
			}
			checkIds(t, got, tt.want)
		})
		t.Run("status/"+tt.name, func(t *testing.T) {
			rows, err := m.StationStatus(ctx, tt.scope)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, r.ChargePointId)
			}
			checkIds(t, got, tt.want)
		})
	}
}

func TestFilteredTransactionsScope(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	tests := []struct {
		name   string
		filter entity.TransactionFilter
		want   []string
	}{
		{"no charge point", entity.TransactionFilter{}, scopeCases[0].want},
		{"charge point", entity.TransactionFilter{ChargePointId: "WB1"}, []string{"WB1"}},
		{"location", entity.TransactionFilter{ChargePointIds: scopeLoc1In}, scopeLoc1},
		{"scope replaces the charge point", entity.TransactionFilter{ChargePointId: "WB1", ChargePointIds: scopeOne}, scopeOne},
		{"nothing", entity.TransactionFilter{ChargePointId: "WB1", ChargePointIds: scopeNone}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			txs, err := m.GetFilteredTransactions(context.Background(), &tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tx := range txs {
				got = append(got, tx.ChargePointId)
			}
			checkIds(t, got, tt.want)
		})
	}
}

// The system and error logs carry a charge point and are narrowed; the
// backend log has none and returns the same records with or without a scope.
func TestReadLogScope(t *testing.T) {
	m := testMongo(t)
	seedScope(t, m)
	ctx := context.Background()

	ids := func(t *testing.T, name string, filter *entity.LogFilter) []string {
		t.Helper()
		raw, err := m.ReadLog(ctx, name, filter)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		switch rows := raw.(type) {
		case []entity.FeatureMessage:
			for _, r := range rows {
				got = append(got, r.ChargePointId)
			}
		case []entity.ErrorRecord:
			for _, r := range rows {
				got = append(got, r.ChargePointId)
			}
		default:
			t.Fatalf("unexpected %T", raw)
		}
		return got
	}

	for _, name := range []string{"sys", "errors"} {
		for _, tt := range scopeCases {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				checkIds(t, ids(t, name, &entity.LogFilter{ChargePointIds: tt.scope}), tt.want)
			})
		}
		t.Run(name+"/charge point without scope", func(t *testing.T) {
			checkIds(t, ids(t, name, &entity.LogFilter{ChargePointId: "WB1"}), []string{"WB1"})
		})
	}

	for _, scope := range [][]string{scopeLoc1, scopeNone} {
		raw, err := m.ReadLog(ctx, "back", &entity.LogFilter{LocationId: "loc1", ChargePointIds: scope})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(raw.([]entity.LogMessage)); n != 2 {
			t.Errorf("back log with scope %v: %d records, want 2", scope, n)
		}
	}
}

// Without a scope the queries are the ones sent before locations existed.
func TestNoScopeKeepsQueries(t *testing.T) {
	hasChargePoint := func(d bson.D) bool {
		for _, e := range d {
			if e.Key == "charge_point_id" {
				return true
			}
		}
		return false
	}
	firstMatch := func(p []bson.D) bson.D { return p[0][0].Value.(bson.D) }

	if hasChargePoint(firstMatch(transactionBasePipeline(mm(0), mm(1), "default", nil))) {
		t.Error("totals: nil scope adds a charge point condition")
	}
	if hasChargePoint(firstMatch(powerBasePipeline(mm(0), mm(1), nil, ""))) {
		t.Error("power: nil scope adds a charge point condition")
	}
	one := firstMatch(powerBasePipeline(mm(0), mm(1), []string{"CP1"}, ""))
	if v := one[len(one)-1]; v.Key != "charge_point_id" || v.Value != "CP1" {
		t.Errorf("power: one charge point is %v, want the equality it was", v)
	}
	if q := logQuery(&entity.LogFilter{ChargePointId: "CP1"}, featureLogFields); len(q) != 1 || q[0].Value != "CP1" {
		t.Errorf("log: charge point query is %v", q)
	}
	if q := logQuery(&entity.LogFilter{ChargePointIds: []string{"A", "B"}}, messageLogFields); len(q) != 0 {
		t.Errorf("backend log: scope applied: %v", q)
	}
}
