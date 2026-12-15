package core

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"evsys-back/entity"
	database_mock "evsys-back/impl/database-mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	privacyTxId       = 7301
	privacyTagOnlyTx  = 7302
	privacyOwnerId    = "user-owner"
	privacyStrangerId = "user-stranger"
)

// fullState is a session with every field P-150 hides set to a value.
func fullState(id int) *entity.ChargeState {
	plan := &entity.PaymentPlan{PlanId: "plan-1", PricePerKwh: 35}
	return &entity.ChargeState{
		TransactionId: id,
		ChargePointId: "PE00003",
		Consumed:      12000,
		Price:         420,
		PaymentBilled: 420,
		PaymentAmount: 420,
		PaymentOrder:  1234,
		PaymentMethod: &entity.PaymentMethod{Description: "Visa 1234", Identifier: "card-token"},
		PaymentOrders: []entity.PaymentOrder{{Order: 1234, Amount: 420}},
		PaymentError:  "declined",
		PaymentPlan:   plan,
		Tariff:        &entity.Tariff{TariffId: "t-1"},
		Username:      "owner",
		IdTag:         "ABC123",
		IdTagNote:     "car of the owner",
		UserTag:       &entity.UserTag{UserId: privacyOwnerId, IdTag: "ABC123", Username: "owner"},
		MeterValues:   []entity.TransactionMeter{{Value: 100, Price: 210}, {Value: 200, Price: 420}},
		Metadata:      map[string]any{"charging_state": "Charging"},
	}
}

func newPrivacyCore(t *testing.T) (*Core, *database_mock.MockDB) {
	t.Helper()
	db := database_mock.NewMockDB()
	db.SeedChargeState(fullState(privacyTxId))
	// A session whose transaction has no user tag: ownership comes from the
	// id_tag registered to the user, as in the transactions list.
	tagOnly := fullState(privacyTagOnlyTx)
	tagOnly.UserTag = nil
	db.SeedChargeState(tagOnly)
	require.NoError(t, db.AddUserTag(context.Background(),
		&entity.UserTag{UserId: privacyOwnerId, IdTag: "abc123", Username: "owner"}))
	return New(newTestLogger(), db), db
}

func TestGetTransactionPrivacy(t *testing.T) {
	ctx := context.Background()
	requesters := []struct {
		name     string
		user     *entity.User
		fullView bool
	}{
		{"owner", &entity.User{UserId: privacyOwnerId, Username: "owner", Role: ""}, true},
		{"other user", &entity.User{UserId: privacyStrangerId, Username: "stranger", Role: ""}, false},
		{"operator", &entity.User{UserId: "op-1", Username: "op", Role: "operator"}, true},
		{"admin", &entity.User{UserId: "admin-1", Username: "admin", Role: "admin"}, true},
	}

	for _, txId := range []int{privacyTxId, privacyTagOnlyTx} {
		for _, rq := range requesters {
			t.Run(fmt.Sprintf("tx%d/%s", txId, rq.name), func(t *testing.T) {
				c, _ := newPrivacyCore(t)
				result, err := c.GetTransaction(ctx, rq.user, txId)
				require.NoError(t, err)
				state, ok := result.(*entity.ChargeState)
				require.True(t, ok)

				// never hidden: the station-side view of the session
				assert.Equal(t, txId, state.TransactionId)
				assert.Equal(t, "PE00003", state.ChargePointId)
				assert.Equal(t, 12000, state.Consumed)
				require.NotEmpty(t, state.MeterValues)
				assert.Equal(t, 200, state.MeterValues[len(state.MeterValues)-1].Value)
				assert.NotNil(t, state.Metadata)

				if rq.fullView {
					assert.Equal(t, 420, state.Price)
					assert.Equal(t, 420, state.PaymentBilled)
					assert.Equal(t, 420, state.PaymentAmount)
					assert.Equal(t, 1234, state.PaymentOrder)
					assert.NotNil(t, state.PaymentMethod)
					assert.NotEmpty(t, state.PaymentOrders)
					assert.Equal(t, "declined", state.PaymentError)
					assert.NotNil(t, state.PaymentPlan)
					assert.NotNil(t, state.Tariff)
					assert.Equal(t, "owner", state.Username)
					assert.Equal(t, "ABC123", state.IdTag)
					assert.Equal(t, "car of the owner", state.IdTagNote)
					assert.Equal(t, 420, state.MeterValues[len(state.MeterValues)-1].Price)
					return
				}

				assert.Zero(t, state.Price)
				assert.Zero(t, state.PaymentBilled)
				assert.Zero(t, state.PaymentAmount)
				assert.Zero(t, state.PaymentOrder)
				assert.Nil(t, state.PaymentMethod)
				assert.Nil(t, state.PaymentOrders)
				assert.Empty(t, state.PaymentError)
				assert.Nil(t, state.PaymentPlan)
				assert.Nil(t, state.Tariff)
				assert.Empty(t, state.Username)
				assert.Empty(t, state.IdTag)
				assert.Empty(t, state.IdTagNote)
				assert.Nil(t, state.UserTag)
				for _, mv := range state.MeterValues {
					assert.Zero(t, mv.Price)
				}
			})
		}
	}
}

// The JSON a non-owner receives keeps the money keys (zeroed) and drops the
// personal ones, so clients that read the money fields still find them.
func TestGetTransactionPrivacyJSONShape(t *testing.T) {
	c, _ := newPrivacyCore(t)
	stranger := &entity.User{UserId: privacyStrangerId, Username: "stranger"}
	result, err := c.GetTransaction(context.Background(), stranger, privacyTxId)
	require.NoError(t, err)

	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))

	for _, key := range []string{"price", "payment_billed", "payment_amount", "payment_order"} {
		v, ok := doc[key]
		assert.True(t, ok, "%s must stay in the response", key)
		assert.EqualValues(t, 0, v, key)
	}
	for _, key := range []string{"payment_method", "payment_orders", "payment_error", "payment_plan",
		"tariff", "username", "id_tag", "id_tag_note", "user_tag"} {
		_, ok := doc[key]
		assert.False(t, ok, "%s must be left out", key)
	}
	assert.NotContains(t, string(raw), "card-token")
	assert.NotContains(t, string(raw), "ABC123")
}

// Redacting must not change the stored session: the owner asking next still
// sees everything.
func TestGetTransactionPrivacyDoesNotTouchSource(t *testing.T) {
	c, _ := newPrivacyCore(t)
	ctx := context.Background()
	_, err := c.GetTransaction(ctx, &entity.User{UserId: privacyStrangerId}, privacyTxId)
	require.NoError(t, err)

	result, err := c.GetTransaction(ctx, &entity.User{UserId: privacyOwnerId}, privacyTxId)
	require.NoError(t, err)
	state := result.(*entity.ChargeState)
	assert.Equal(t, 420, state.Price)
	assert.Equal(t, "ABC123", state.IdTag)
	assert.Equal(t, 420, state.MeterValues[len(state.MeterValues)-1].Price)
}

func TestGetTransactionNoUser(t *testing.T) {
	c, _ := newPrivacyCore(t)
	_, err := c.GetTransaction(context.Background(), nil, privacyTxId)
	assert.Error(t, err)
}

// TestSeesTransactionInFull is the decision the WebSocket listener of a
// session takes (P-230); it must agree with GetTransaction above.
func TestSeesTransactionInFull(t *testing.T) {
	ctx := context.Background()
	requesters := []struct {
		name     string
		user     *entity.User
		fullView bool
	}{
		{"owner", &entity.User{UserId: privacyOwnerId, Username: "owner"}, true},
		{"other user", &entity.User{UserId: privacyStrangerId, Username: "stranger"}, false},
		{"operator", &entity.User{UserId: "op-1", Username: "op", Role: "operator"}, true},
		{"admin", &entity.User{UserId: "admin-1", Username: "admin", Role: "admin"}, true},
		{"no user", nil, false},
	}
	for _, txId := range []int{privacyTxId, privacyTagOnlyTx} {
		for _, rq := range requesters {
			t.Run(fmt.Sprintf("tx%d/%s", txId, rq.name), func(t *testing.T) {
				c, _ := newPrivacyCore(t)
				full, err := c.SeesTransactionInFull(ctx, rq.user, txId)
				require.NoError(t, err)
				assert.Equal(t, rq.fullView, full)
			})
		}
	}

	t.Run("missing session is nobody's", func(t *testing.T) {
		c, _ := newPrivacyCore(t)
		full, err := c.SeesTransactionInFull(ctx, &entity.User{UserId: privacyOwnerId}, 999999)
		require.NoError(t, err)
		assert.False(t, full)
	})
}
