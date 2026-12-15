package core

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"evsys-back/entity"
	database_mock "evsys-back/impl/database-mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-245: every refusal of a start has its own text for the user, anything
// else the general one, and the detail never reaches it.
func TestStartRefusalInfo(t *testing.T) {
	kinds := []error{ErrNoPaymentMethod, ErrCardFailed, ErrCardExpiring, ErrCardNotFound,
		ErrUnpaidSession, ErrPaymentPending, ErrStationUnavailable}
	seen := map[string]bool{}
	for _, kind := range kinds {
		err := refuse(kind, "detail SIS0334 card-7f3a9c")
		info := StartRefusalInfo(err)
		assert.NotEqual(t, startRefusalGeneric, info, "%v has its own text", kind)
		assert.False(t, seen[info], "%v shares its text", kind)
		seen[info] = true
		assert.NotContains(t, info, "SIS0334")
		assert.True(t, errors.Is(err, kind))
		assert.Equal(t, "detail SIS0334 card-7f3a9c", err.Error(), "the log keeps the detail as before")
		// wrapped again on the way up
		assert.Equal(t, info, StartRefusalInfo(fmt.Errorf("start: %w", err)))
	}
	for _, other := range []error{
		errors.New("resolve user tag: server selection timeout"),
		errors.New("user tag 04A1B2C39A32 has no user id"),
		nil,
	} {
		assert.Equal(t, startRefusalGeneric, StartRefusalInfo(other))
	}
}

// The refusals of the start check itself, by kind.
func TestStartRefusalKinds(t *testing.T) {
	cases := []struct {
		name      string
		cards     []*entity.PaymentMethod
		paymentId string
		kind      error
	}{
		{"no card", nil, "", ErrNoPaymentMethod},
		{"only an expired card", []*entity.PaymentMethod{{Identifier: "c1", ExpiryDate: "2001"}}, "", ErrNoPaymentMethod},
		{"chosen card failed", []*entity.PaymentMethod{{Identifier: "c1", ExpiryDate: "3012", FailCount: 1}}, "c1", ErrCardFailed},
		{"chosen card expires", []*entity.PaymentMethod{{Identifier: "c1", ExpiryDate: "2001"}}, "c1", ErrCardExpiring},
		{"chosen card unknown", []*entity.PaymentMethod{{Identifier: "c1", ExpiryDate: "3012"}}, "c2", ErrCardNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := database_mock.NewMockDB()
			c := New(newTestLogger(), db)
			withTag(t, db)
			for _, card := range tc.cards {
				card.UserId = "uid-389b1"
				require.NoError(t, db.SavePaymentMethod(context.Background(), card))
			}
			req := *startRequest
			req.PaymentMethodId = tc.paymentId
			err := c.validateStartTransactionPaymentMethod(context.Background(), &req)
			assert.ErrorIs(t, err, tc.kind)
		})
	}

	t.Run("tag lookup fails", func(t *testing.T) {
		c := New(newTestLogger(), database_mock.NewMockDB())
		err := c.validateStartTransactionPaymentMethod(context.Background(), startRequest)
		require.Error(t, err)
		assert.Equal(t, startRefusalGeneric, StartRefusalInfo(err))
	})
}

// A debt that cannot be charged now is ErrUnpaidSession, both ways it fails.
func TestStartRefusalDebt(t *testing.T) {
	c, db, redsys := unbilled(t, &entity.PaymentMethod{Identifier: "card", CofTid: "cof", ExpiryDate: "3012", IsDefault: true})
	withTag(t, db)
	redsys.decline = "SIS0334"
	err := c.validateStartTransactionPaymentMethod(context.Background(), startRequest)
	assert.ErrorIs(t, err, ErrUnpaidSession)
}

func TestWsStartCentralSystemFailure(t *testing.T) {
	c := New(newTestLogger(), database_mock.NewMockDB())
	err := c.WsRequest(nil, &entity.UserRequest{Command: entity.StartTransaction})
	assert.ErrorIs(t, err, ErrStationUnavailable, "no central system")
	assert.Equal(t, "central system is not connected", err.Error())
}
