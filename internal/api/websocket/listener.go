package websocket

import (
	"context"
	"evsys-back/entity"
	"evsys-back/internal/lib/sl"
	"fmt"
	"log/slog"
	"time"
)

func (c *Client) listenForTransactionStart(timeStart time.Time) {

	maxTimeout := 90
	waitStep := 2

	duration := maxTimeout - int(time.Since(timeStart).Seconds())
	if duration <= 0 {
		return
	}
	ticker := time.NewTicker(time.Duration(waitStep) * time.Second)
	pause := time.NewTimer(time.Duration(duration) * time.Second)

	defer func() {
		ticker.Stop()
		pause.Stop()
		if !c.isClosed.Load() {
			c.statusReader.ClearStatus(c.id)
		}
	}()

	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
			transaction, err := c.statusReader.GetTransactionAfter(ctx, c.id, timeStart)
			cancel()
			if err != nil {
				if c.ctx.Err() != nil {
					return // closed while asking
				}
				c.log().Error("get transaction", sl.Err(err))
				continue
			}
			if transaction.TransactionId > -1 {
				c.WsResponse(&entity.WsResponse{
					Status: entity.Success,
					Stage:  entity.Start,
					Id:     transaction.TransactionId,
					Info:   fmt.Sprintf("transaction started: %v", transaction.TransactionId),
				})
				return
			} else {
				seconds := int(time.Since(timeStart).Seconds())
				progress := seconds * 100 / maxTimeout
				c.WsResponse(&entity.WsResponse{
					Status:   entity.Waiting,
					Stage:    entity.Start,
					Id:       -1,
					Info:     fmt.Sprintf("waiting %vs; %v%%", seconds, progress),
					Progress: progress,
				})
			}
		case <-pause.C:
			c.WsResponse(&entity.WsResponse{
				Status: entity.Error,
				Stage:  entity.Start,
				Info:   "timeout",
			})
			return
		}
	}
}

func (c *Client) listenForTransactionStop(timeStart time.Time, transactionId int) {

	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	_, err := c.statusReader.GetTransaction(ctx, transactionId)
	cancel()
	if err != nil {
		c.WsResponse(&entity.WsResponse{
			Status: entity.Error,
			Stage:  entity.Stop,
			Info:   fmt.Sprintf("%v", err),
		})
		return
	}

	maxTimeout := 90
	waitStep := 3

	duration := maxTimeout - int(time.Since(timeStart).Seconds())
	if duration <= 0 {
		return
	}
	ticker := time.NewTicker(time.Duration(waitStep) * time.Second)
	pause := time.NewTimer(time.Duration(duration) * time.Second)

	defer func() {
		ticker.Stop()
		pause.Stop()
		if !c.isClosed.Load() {
			c.statusReader.ClearStatus(c.id)
		}
	}()

	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
			transaction, err := c.statusReader.GetTransaction(ctx, transactionId)
			cancel()
			if err != nil {
				if c.ctx.Err() != nil {
					return // closed while asking
				}
				c.log().Error("get transaction", sl.Err(err))
				continue
			}
			if transaction.IsFinished {
				c.WsResponse(&entity.WsResponse{
					Status: entity.Success,
					Stage:  entity.Stop,
					Id:     transaction.TransactionId,
					Info:   fmt.Sprintf("transaction stopped: %v", transaction.TransactionId),
				})
				return
			} else {
				seconds := int(time.Since(timeStart).Seconds())
				progress := seconds * 100 / maxTimeout
				c.WsResponse(&entity.WsResponse{
					Status:   entity.Waiting,
					Stage:    entity.Stop,
					Id:       transaction.TransactionId,
					Info:     fmt.Sprintf("waiting %vs; %v%%", seconds, progress),
					Progress: progress,
				})
			}
		case <-pause.C:
			c.WsResponse(&entity.WsResponse{
				Status: entity.Error,
				Stage:  entity.Stop,
				Info:   "timeout",
			})
			return
		}
	}
}

// How often a session listener looks for new meter values, and the pause
// between two values sent at once. Variables for the tests only.
var (
	transactionStateStep = 5 * time.Second
	meterValuePause      = time.Second
)

func (c *Client) listenForTransactionState(transactionId int) {
	if transactionId < 0 {
		return
	}

	lastMeterValue := time.Now()
	ticker := time.NewTicker(transactionStateStep)

	defer func() {
		ticker.Stop()
	}()

	// Anyone may listen to a session on a shared station, but only its owner,
	// an admin or an operator sees its price, as on /transactions/info
	// (P-150, P-230). Decided once per subscription; until the answer comes,
	// the values go without the price.
	access := transactionAccess{}

	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
		c.mux.Lock()
		_, ok := c.listeners[transactionId]
		c.mux.Unlock()
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
		values, _ := c.statusReader.GetLastMeterValues(ctx, transactionId, lastMeterValue)
		cancel()
		if values == nil {
			continue
		}
		full := access.full(c, transactionId)
		for i := range values {
			values[i].Timestamp = values[i].Time.Unix()
			if !full {
				values[i].HideMoney()
			}
			c.WsResponse(&entity.WsResponse{
				Status:          entity.Value,
				Stage:           entity.Info,
				Info:            values[i].Measurand,
				Power:           values[i].ConsumedEnergy,
				PowerRate:       values[i].PowerRate,
				SoC:             values[i].BatteryLevel,
				Price:           values[i].Price,
				Minute:          values[i].Minute,
				Id:              transactionId,
				ConnectorId:     values[i].ConnectorId,
				ConnectorStatus: values[i].ConnectorStatus,
				MeterValue:      &values[i],
			})
			lastMeterValue = values[i].Time
			if !c.sleep(meterValuePause) {
				return
			}
		}
	}
}

// transactionAccess remembers whether the client may see the money of the
// session it listens to. A failed check is not remembered: the values of that
// tick go without the price and the next tick asks again.
type transactionAccess struct {
	known  bool
	inFull bool
}

func (a *transactionAccess) full(c *Client, transactionId int) bool {
	if a.known {
		return a.inFull
	}
	if c.user == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	inFull, err := c.core.SeesTransactionInFull(ctx, c.user, transactionId)
	cancel()
	if err != nil {
		c.log().Error("listen transaction: check access", slog.Int("transaction_id", transactionId), sl.Err(err))
		return false
	}
	a.known, a.inFull = true, inFull
	return inFull
}

// sleep waits d, or less when the client closes: false then.
func (c *Client) sleep(d time.Duration) bool {
	if d <= 0 {
		return c.ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-c.ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
