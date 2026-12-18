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
