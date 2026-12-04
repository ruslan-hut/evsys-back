package core

import (
	"testing"
	"time"
)

func TestDashboardLoadWindowFor(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		from, to   time.Time
		bucket     int
		wantFrom   time.Time
		wantTo     time.Time
		wantBucket int
		wantErr    bool
	}{
		{"default is the last 12 hours", midnight, now, 0, now.Add(-12 * time.Hour), now, 5, false},
		{"period in requested buckets", midnight, now, 5, midnight, now, 5, false},
		{"end clamped to now", midnight, now.Add(time.Hour), 60, midnight, now, 60, false},
		{"30 days in 4 hour buckets", now.AddDate(0, 0, -30), now, 240, now.AddDate(0, 0, -30), now, 240, false},
		{"bucket not dividing a day", midnight, now, 7, time.Time{}, time.Time{}, 0, true},
		{"bucket over a day", midnight, now, 2880, time.Time{}, time.Time{}, 0, true},
		{"too many buckets", now.AddDate(0, 0, -30), now, 5, time.Time{}, time.Time{}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, bucket, err := dashboardLoadWindowFor(tt.from, tt.to, tt.bucket, now)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !from.Equal(tt.wantFrom) || !to.Equal(tt.wantTo) || bucket != tt.wantBucket {
				t.Errorf("got %v..%v / %d, want %v..%v / %d", from, to, bucket, tt.wantFrom, tt.wantTo, tt.wantBucket)
			}
		})
	}
}
