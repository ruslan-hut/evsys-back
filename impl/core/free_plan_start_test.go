package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"evsys-back/entity"
	database_mock "evsys-back/impl/database-mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-251: a user on a free plan starts from the app without a card.
func TestStartOnFreePlan(t *testing.T) {
	now := time.Now()
	window := func(from, to time.Duration) (string, string) {
		return now.Add(from).Format("15:04"), now.Add(to).Format("15:04")
	}
	openFrom, openTo := window(-time.Hour, time.Hour)
	shutFrom, shutTo := window(2*time.Hour, 3*time.Hour)

	tests := []struct {
		name    string
		plan    *entity.PaymentPlan // the user's plan; nil: the user has none
		debt    bool                // an unpaid session; its card is declined
		wantErr error
	}{
		{"free plan, no window", &entity.PaymentPlan{PlanId: "free", IsActive: true}, false, nil},
		{"free plan, window open", &entity.PaymentPlan{PlanId: "free", IsActive: true, StartTime: openFrom, EndTime: openTo}, false, nil},
		{"free plan, window shut", &entity.PaymentPlan{PlanId: "free", IsActive: true, StartTime: shutFrom, EndTime: shutTo}, false, ErrNoPaymentMethod},
		{"free plan, inactive", &entity.PaymentPlan{PlanId: "free"}, false, ErrNoPaymentMethod},
		{"paid plan", &entity.PaymentPlan{PlanId: "office", IsActive: true, PricePerHour: 100}, false, ErrNoPaymentMethod},
		{"default plan", nil, false, ErrNoPaymentMethod},
		{"free plan with an unpaid session", &entity.PaymentPlan{PlanId: "free", IsActive: true}, true, ErrUnpaidSession},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			db := database_mock.NewMockDB()
			c := New(newTestLogger(), db)
			c.SetPlanLocation(time.Local)
			user := &entity.User{Username: "user_389b1", UserId: "uid-389b1"}
			if tt.plan != nil {
				db.SeedPaymentPlan(tt.plan)
				user.PaymentPlan = tt.plan.PlanId
			}
			db.SeedUser(user)
			withTag(t, db)
			if tt.debt {
				redsys := &stubRedsys{decline: "SIS0334"}
				c.SetRedsys(redsys)
				// a card that is declined: the debt cannot be settled
				require.NoError(t, db.SavePaymentMethod(ctx, &entity.PaymentMethod{
					Identifier: "declined-card", UserId: "uid-389b1", CofTid: "cof", ExpiryDate: "3012", IsDefault: true}))
				db.SeedTransaction(&entity.Transaction{
					TransactionId: 5092, ChargePointId: "PE00001", ConnectorId: 1, IdTag: "TAG", IsFinished: true,
					MeterStop: 67204, PaymentAmount: 3024,
					UserTag: &entity.UserTag{IdTag: "TAG", UserId: "uid-389b1", Username: "user_389b1"},
				})
			}

			err := c.validateStartTransactionPaymentMethod(ctx, startRequest)
			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.True(t, errors.Is(err, tt.wantErr), "got %v, want %v", err, tt.wantErr)
		})
	}
}

// The same instants are in evsys billing/affleck_test.go
// (TestChoosePaymentPlanMadridWindow): both services must pick the same plan.
// The user's plan is free, the default is paid, so free means the user's plan.
func TestStartsFreeMadridWindow(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	require.NoError(t, err)
	day := &entity.PaymentPlan{PlanId: "test", IsActive: true, StartTime: "12:00", EndTime: "21:00"}
	night := &entity.PaymentPlan{PlanId: "night", IsActive: true, StartTime: "22:00", EndTime: "06:00"}

	tests := []struct {
		name string
		plan *entity.PaymentPlan
		now  string
		free bool
	}{
		{"winter 11:30 UTC is 12:30 Madrid", day, "2026-12-18T11:30:00Z", true},
		{"winter 10:59 UTC is 11:59 Madrid", day, "2026-12-18T10:59:00Z", false},
		{"winter 20:00 UTC is 21:00 Madrid, end inclusive", day, "2026-12-18T20:00:00Z", true},
		{"winter 20:30 UTC is 21:30 Madrid", day, "2026-12-18T20:30:00Z", false},
		{"summer 10:30 UTC is 12:30 Madrid", day, "2026-07-15T10:30:00Z", true},
		{"summer 19:30 UTC is 21:30 Madrid", day, "2026-07-15T19:30:00Z", false},
		{"past midnight, 22:30 UTC is 23:30 Madrid", night, "2026-12-18T22:30:00Z", true},
		{"past midnight, 05:30 UTC is 06:30 Madrid", night, "2026-12-18T05:30:00Z", false},
		{"past midnight, 04:30 UTC is 05:30 Madrid", night, "2026-12-18T04:30:00Z", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tt.now)
			require.NoError(t, err)
			db := database_mock.NewMockDB()
			db.SeedPaymentPlan(tt.plan)
			db.SeedUser(&entity.User{Username: "u", UserId: "uid", PaymentPlan: tt.plan.PlanId})
			c := New(newTestLogger(), db)
			c.SetPlanLocation(madrid)
			assert.Equal(t, tt.free, c.startsFree(context.Background(), "u", now))
		})
	}
}
