package core

import (
	"context"
	"errors"
	"evsys-back/entity"
	"fmt"
	"time"
)

// maxOrderNumberTries bounds the search for a free order number. Numbers past
// the last order are free unless an order with a wrong time_opened hides the
// real last one.
const maxOrderNumberTries = 100

var (
	// errOrderUnavailable is the one answer for an order that is someone
	// else's, closed or missing: order numbers run in sequence, and a
	// different text for each case would let a caller probe them.
	errOrderUnavailable = errors.New("order is not available")
	errOrderSession     = errors.New("paying a session is not supported here")
	errOrderCard        = errors.New("unknown payment method")
)

// SetOrder answers POST /payment/order, which every signed-in user may call
// (P-285). The clients use it for one thing, enrolling a card, and it does no
// more than that:
//   - a new order takes only amount, currency, description and the user's own
//     card from the request; number, owner, time and state are the server's;
//   - a request with an order number writes nothing: the user's own open order
//     is returned as stored, anything else is refused;
//   - an order for a session is refused. Its answer from Redsys would count as
//     payment of the session, whatever the amount. Sessions are charged by
//     payTransaction, which does not come through here.
func (c *Core) SetOrder(ctx context.Context, user *entity.User, request *entity.PaymentOrder) (*entity.PaymentOrder, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	if request == nil {
		return nil, fmt.Errorf("order is nil")
	}

	if request.Order != 0 {
		return c.ownOpenOrder(ctx, user, request.Order)
	}
	if request.TransactionId != 0 {
		return nil, errOrderSession
	}
	if request.Identifier != "" {
		methods, err := c.repo.GetPaymentMethods(ctx, user.UserId)
		if err != nil {
			return nil, fmt.Errorf("get payment methods: %w", err)
		}
		if !hasCard(methods, request.Identifier) {
			return nil, errOrderCard
		}
	}

	order := &entity.PaymentOrder{
		UserId:      user.UserId,
		UserName:    user.Username,
		Amount:      request.Amount,
		Currency:    request.Currency,
		Description: request.Description,
		Identifier:  request.Identifier,
	}
	if err := c.addOrder(ctx, order); err != nil {
		return nil, err
	}
	return order, nil
}

func hasCard(methods []*entity.PaymentMethod, identifier string) bool {
	for _, pm := range methods {
		if pm != nil && pm.Identifier == identifier {
			return true
		}
	}
	return false
}

func (c *Core) ownOpenOrder(ctx context.Context, user *entity.User, number int) (*entity.PaymentOrder, error) {
	order, err := c.repo.GetPaymentOrder(ctx, number)
	if err != nil {
		return nil, fmt.Errorf("get payment order: %w", err)
	}
	if order == nil || order.IsCompleted || user.UserId == "" || order.UserId != user.UserId {
		return nil, errOrderUnavailable
	}
	return order, nil
}

// addOrder numbers and stores a new order without ever replacing a stored one:
// two requests at the same moment read the same last number, and the later
// write would take over the earlier order together with the card enrolled on it.
//
// The last order is the one opened last, and MongoDB keeps milliseconds: orders
// of the same millisecond would tie and hide the higher number, so each is
// opened after the one before it.
//
// payTransaction does not come through here: it still overwrites an order
// whose number it has read as free.
func (c *Core) addOrder(ctx context.Context, order *entity.PaymentOrder) error {
	c.newOrder.Lock()
	defer c.newOrder.Unlock()

	order.Order = 1200
	order.TimeOpened = time.Now().Truncate(time.Millisecond)
	last, _ := c.repo.GetLastOrder(ctx)
	if last != nil {
		order.Order = last.Order + 1
		// not after a wrong time in the future, that would keep it going
		if ahead := last.TimeOpened.Sub(order.TimeOpened); ahead >= 0 && ahead < time.Second {
			order.TimeOpened = last.TimeOpened.Add(time.Millisecond)
		}
	}
	for range maxOrderNumberTries {
		added, err := c.repo.AddPaymentOrder(ctx, order)
		if err != nil {
			return err
		}
		if added {
			return nil
		}
		order.Order++
	}
	return fmt.Errorf("no free order number up to %d", order.Order)
}
