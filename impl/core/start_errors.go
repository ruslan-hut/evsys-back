package core

import (
	"errors"
	"fmt"
)

// Refusals of a WebSocket StartTransaction (P-245). WsRequest wraps them with
// the details, which stay in the evsys-back log; the client gets only
// StartRefusalInfo of the error, so no MongoDB or Redsys text, tag id or card
// id reaches it.
var (
	// ErrNoPaymentMethod: no card without failures that is good for another month.
	ErrNoPaymentMethod = errors.New("no usable payment method")
	// ErrCardFailed: the chosen card has failed payments.
	ErrCardFailed = errors.New("selected payment method has failed previous transactions")
	// ErrCardExpiring: the chosen card expires within a month.
	ErrCardExpiring = errors.New("selected payment method expires within one month")
	// ErrCardNotFound: the chosen card is not one of the user's.
	ErrCardNotFound = errors.New("selected payment method not found for user")
	// ErrUnpaidSession: a previous session is owed and could not be charged now.
	ErrUnpaidSession = errors.New("previous session is unpaid")
	// ErrPaymentPending: the charge of a previous session is still running.
	ErrPaymentPending = errors.New("payment for previous session is still being processed")
	// ErrStationUnavailable: the central system is not connected or did not
	// take the command (station offline, connector unknown, refused).
	ErrStationUnavailable = errors.New("central system did not accept the command")
)

// startRefusalGeneric is the answer to any other failure: a database error,
// a tag without a user.
const startRefusalGeneric = "The session could not be started. Try again later or contact support."

var startRefusals = []struct {
	err  error
	info string
}{
	{ErrNoPaymentMethod, "No usable payment card. Add a new card or contact support."},
	{ErrCardFailed, "The selected card failed on a previous payment. Choose another card."},
	{ErrCardExpiring, "The selected card expires within a month. Add a new card."},
	{ErrCardNotFound, "The selected card was not found. Choose another card."},
	{ErrUnpaidSession, "Your previous session could not be paid. Update your payment method."},
	{ErrPaymentPending, "Payment for your previous session is still being processed. Try again in a minute."},
	{ErrStationUnavailable, "The charging station is unavailable or did not accept the command. Try again later."},
}

// StartRefusalInfo is the reason for a refused start as the user is told it:
// one short text per kind of refusal, a general one for anything else.
func StartRefusalInfo(err error) string {
	for _, r := range startRefusals {
		if errors.Is(err, r.err) {
			return r.info
		}
	}
	return startRefusalGeneric
}

// refusal is an error of one of the kinds above whose text is the detail
// alone, as it was logged (and, for a stop, answered) before P-245.
type refusal struct {
	kind error
	msg  string
}

func (r *refusal) Error() string { return r.msg }
func (r *refusal) Unwrap() error { return r.kind }

// refuse builds a refusal of the given kind; format and args are the detail.
func refuse(kind error, format string, args ...any) error {
	return &refusal{kind: kind, msg: fmt.Sprintf(format, args...)}
}
