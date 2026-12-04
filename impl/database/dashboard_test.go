package database

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

func TestDashboardTotals(t *testing.T) {
	m := testMongo(t)
	seedSite(t, m)
	unfinished := tx(5, "PE00001", 2, 0, 30, 0)
	unfinished["is_finished"] = false
	delete(unfinished, "time_stop")
	empty := tx(6, "PE00002", 1, 0, 0, 20)
	empty["meter_stop"] = 0
	seed(t, m, collectionTransactions,
		tx(1, "PE00001", 1, 0, 0, 40),
		tx(2, "PE00002", 1, 0, 10, 30),
		tx(3, "WB1", 1, 0, 5, 55),
		tx(4, "ORPHAN", 1, 0, 5, 55),
		// finished before the window
		tx(7, "PE00003", 1, 0, -120, -61),
		unfinished,
		empty,
	)

	tests := []struct {
		name       string
		location   string
		wantCount  int
		wantEnergy int
	}{
		{"network", "", 4, 4000},
		{"location", "loc1", 2, 2000},
		{"other location", "loc2", 1, 1000},
		{"unknown location", "nope", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.DashboardTotals(context.Background(), mm(-60), mm(60), tt.location)
			if err != nil {
				t.Fatalf("DashboardTotals: %v", err)
			}
			if got.Transactions != tt.wantCount || got.EnergyWh != tt.wantEnergy {
				t.Errorf("got %d sessions / %d Wh, want %d / %d", got.Transactions, got.EnergyWh, tt.wantCount, tt.wantEnergy)
			}
		})
	}
}

// Two sessions drawing in the same minutes add up; a second sample of one
// session in the same minute does not.
func TestLocationLoad(t *testing.T) {
	m := testMongo(t)
	seedSite(t, m)
	// A running session has no samples on the transaction yet: evsys keeps
	// them in meter_values, one per measurand and minute, until it stops.
	live := tx(3, "PE00002", 1, 0, 0, 0)
	live["is_finished"] = false
	delete(live, "time_stop")
	seed(t, m, collectionMeterValues,
		liveSample(3, "Energy.Active.Import.Register", 4000, mm(1)),
		liveSample(3, "Power.Active.Import", 4000, mm(1)),
		liveSample(3, "Energy.Active.Import.Register", 4000, mm(2)),
		// a session at another site
		liveSample(9, "Energy.Active.Import.Register", 5000, mm(1)),
	)
	seed(t, m, collectionTransactions,
		bson.M{"transaction_id": 9, "charge_point_id": "WB1", "is_finished": false, "time_start": mm(0)},
		tx(1, "PE00001", 1, 0, 0, 20,
			sample(7000, mm(1)), sample(7000, mm(1).Add(20e9)), sample(7000, mm(2)), sample(11000, mm(6))),
		live,
		tx(2, "WB1", 1, 0, 0, 20, sample(3000, mm(1))),
	)

	got, err := m.LocationLoad(context.Background(), mm(0), mm(30), "loc1", 5)
	if err != nil {
		t.Fatalf("LocationLoad: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d buckets, want 2: %+v", len(got), got)
	}
	// minutes 1 and 2 at 11 kW over a 5 minute bucket
	if got[0].MaxPowerW != 11000 || got[0].PowerW != 4400 {
		t.Errorf("first bucket = %+v, want max 11000, mean 4400", got[0])
	}
	if !got[0].Time.Equal(mm(0)) || !got[1].Time.Equal(mm(5)) {
		t.Errorf("bucket times = %v, %v", got[0].Time, got[1].Time)
	}
	if got[1].MaxPowerW != 11000 || got[1].PowerW != 2200 {
		t.Errorf("second bucket = %+v, want max 11000, mean 2200", got[1])
	}

	hourly, err := m.LocationLoad(context.Background(), mm(0), mm(30), "loc1", 60)
	if err != nil {
		t.Fatalf("LocationLoad: %v", err)
	}
	// 22000 + 11000 watt-minutes over an hour
	if len(hourly) != 1 || hourly[0].MaxPowerW != 11000 || hourly[0].PowerW != 550 {
		t.Errorf("hourly = %+v, want one bucket, max 11000, mean 550", hourly)
	}

	network, err := m.LocationLoad(context.Background(), mm(0), mm(30), "", 5)
	if err != nil {
		t.Fatalf("LocationLoad: %v", err)
	}
	if len(network) == 0 || network[0].MaxPowerW != 19000 {
		t.Errorf("network first bucket = %+v, want max 19000", network)
	}
}

func liveSample(txn int, measurand string, watts int, at time.Time) bson.M {
	return bson.M{"transaction_id": txn, "measurand": measurand, "minute": at.Minute(), "power_rate": watts, "time": at}
}
