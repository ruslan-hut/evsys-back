package core

import (
	"context"
	"fmt"
	"strings"

	"evsys-back/entity"
)

// isTransactionOwner tells whether the session belongs to the user. The user
// tag stored on the transaction decides first, as for the receipt; a session
// without one is the user's when its id_tag is registered to them, which is
// how the transactions list finds the user's sessions (case-insensitive,
// as there).
func (c *Core) isTransactionOwner(ctx context.Context, user *entity.User, state *entity.ChargeState) (bool, error) {
	return c.isOwner(ctx, user, state.UserTag, state.IdTag)
}

// isOwner is isTransactionOwner over the two fields that decide it, so that
// the stop check (P-233) reads the transaction and applies the same rule.
func (c *Core) isOwner(ctx context.Context, user *entity.User, userTag *entity.UserTag, stateIdTag string) (bool, error) {
	if user == nil || user.UserId == "" {
		return false, nil
	}
	if userTag != nil && userTag.UserId != "" {
		return userTag.UserId == user.UserId, nil
	}
	idTag := strings.TrimSpace(stateIdTag)
	if idTag == "" {
		return false, nil
	}
	tags, err := c.repo.GetUserTags(ctx, user.UserId)
	if err != nil {
		return false, fmt.Errorf("get user tags: %w", err)
	}
	for _, tag := range tags {
		if strings.EqualFold(tag.IdTag, idTag) {
			return true, nil
		}
	}
	return false, nil
}

// redactForeignState returns a copy of the session without the money and the
// identity of the user who charged: what another user may see of a session on
// a shared station. Money fields without omitempty are zeroed, so the response
// keeps its shape for the clients; the rest are left out.
func redactForeignState(state *entity.ChargeState) *entity.ChargeState {
	r := *state
	r.Price = 0
	r.PaymentBilled = 0
	r.PaymentAmount = 0
	r.PaymentOrder = 0
	r.PaymentMethod = nil
	r.PaymentOrders = nil
	r.PaymentError = ""
	r.PaymentPlan = nil
	r.Tariff = nil
	r.Username = ""
	r.IdTag = ""
	r.IdTagNote = ""
	r.UserTag = nil
	// Meter values carry the running price of the session.
	if len(state.MeterValues) > 0 {
		r.MeterValues = make([]entity.TransactionMeter, len(state.MeterValues))
		copy(r.MeterValues, state.MeterValues)
		for i := range r.MeterValues {
			r.MeterValues[i].HideMoney()
		}
	}
	return &r
}

// SeesTransactionInFull tells whether the user may see the money of a
// session: its owner, an admin or an operator. Everyone else gets what
// GetTransaction gives them after P-150; the WebSocket listener of a session
// uses this to give the same answer as /transactions/info (P-230). A session
// that does not exist is nobody's.
func (c *Core) SeesTransactionInFull(ctx context.Context, user *entity.User, id int) (bool, error) {
	if user == nil {
		return false, nil
	}
	if user.IsPowerUser() {
		return true, nil
	}
	state, err := c.repo.GetTransactionState(ctx, user.UserId, user.AccessLevel, id)
	if err != nil {
		return false, err
	}
	if state == nil {
		return false, nil
	}
	return c.isTransactionOwner(ctx, user, state)
}
