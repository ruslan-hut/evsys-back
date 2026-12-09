package transactions

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
)

// A location alone is a filter for a power user; anyone else keeps the list
// of their own sessions, as before.
func TestListReadsLocation(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	operator := &entity.User{Username: "op", Role: "operator"}
	customer := &entity.User{Username: "ana"}

	tests := []struct {
		name          string
		user          *entity.User
		query         string
		wantFiltered  bool
		chargePointId string
		locationId    string
	}{
		{"no parameters", operator, "", false, "", ""},
		{"location", operator, "location_id=loc1", true, "", "loc1"},
		{"empty location", operator, "location_id=", false, "", ""},
		{"charge point and location", operator, "charge_point_id=CP1&location_id=loc1", true, "CP1", "loc1"},
		{"charge point only", operator, "charge_point_id=CP1", true, "CP1", ""},
		{"customer with location", customer, "location_id=loc1", false, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubTransactions{}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions/list?"+tt.query, nil)
			req = req.WithContext(cont.PutUser(req.Context(), tt.user))
			rec := httptest.NewRecorder()

			List(logger, stub).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if filtered := stub.filter != nil; filtered != tt.wantFiltered {
				t.Fatalf("filtered = %v, want %v (own list calls %d)", filtered, tt.wantFiltered, stub.ownCalls)
			}
			if !tt.wantFiltered {
				if stub.ownCalls != 1 {
					t.Errorf("own list calls = %d, want 1", stub.ownCalls)
				}
				return
			}
			if stub.filter.ChargePointId != tt.chargePointId || stub.filter.LocationId != tt.locationId {
				t.Errorf("got %q/%q, want %q/%q", stub.filter.ChargePointId, stub.filter.LocationId, tt.chargePointId, tt.locationId)
			}
		})
	}
}
