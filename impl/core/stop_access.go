package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"evsys-back/entity"
)

// featureRemoteStop is the central system command both stop paths end in:
// the WebSocket StopTransaction and POST /csc RemoteStopTransaction.
const featureRemoteStop = "RemoteStopTransaction"

// stopCheckTimeout bounds the database reads of the stop check.
const stopCheckTimeout = 5 * time.Second

// ErrStopDenied is the refusal of a stop request. The wrapped text says why;
// the caller answers it the way its path answers any refusal.
var ErrStopDenied = errors.New("stop denied")

// checkStopAccess decides whether the user may stop the session (P-233).
// Admins and operators may stop anything, as the station's own controls do.
// Anyone else only a session that exists, is not finished, is theirs (the
// same ownership rule as /transactions/info and ListenTransaction) and runs on
// the given charge point and connector: the command goes to the station, and
// a mismatched pair would otherwise stop another session on it.
func (c *Core) checkStopAccess(ctx context.Context, user *entity.User, chargePointId string, connectorId, transactionId int) error {
	if user == nil {
		return fmt.Errorf("%w: not signed in", ErrStopDenied)
	}
	if user.IsPowerUser() {
		return nil
	}
	if transactionId <= 0 {
		return fmt.Errorf("%w: invalid transaction id", ErrStopDenied)
	}
	tx, err := c.repo.GetTransaction(ctx, transactionId)
	if err != nil {
		return fmt.Errorf("get transaction: %w", err)
	}
	if tx == nil {
		return fmt.Errorf("%w: transaction %d not found", ErrStopDenied, transactionId)
	}
	if tx.IsFinished {
		return fmt.Errorf("%w: transaction %d is already finished", ErrStopDenied, transactionId)
	}
	if tx.ChargePointId != chargePointId || tx.ConnectorId != connectorId {
		return fmt.Errorf("%w: transaction %d is not on %s connector %d", ErrStopDenied, transactionId, chargePointId, connectorId)
	}
	owner, err := c.isOwner(ctx, user, tx.UserTag, tx.IdTag)
	if err != nil {
		return err
	}
	if !owner {
		return fmt.Errorf("%w: not your session", ErrStopDenied)
	}
	return nil
}

// checkCommandStop applies checkStopAccess to a /csc RemoteStopTransaction,
// whose payload is the transaction id.
func (c *Core) checkCommandStop(user *entity.User, command *entity.CentralSystemCommand) error {
	if user != nil && user.IsPowerUser() {
		return nil
	}
	id, err := strconv.Atoi(strings.TrimSpace(command.Payload))
	if err != nil {
		return fmt.Errorf("%w: invalid transaction id", ErrStopDenied)
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopCheckTimeout)
	defer cancel()
	return c.checkStopAccess(ctx, user, command.ChargePointId, command.ConnectorId, id)
}
