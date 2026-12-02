package core

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"evsys-back/entity"
	"evsys-back/impl/holded"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubAuth satisfies requirePowerUser, which only checks that an
// authenticator is set; the role is on the user.
type stubAuth struct{ Authenticator }

var (
	operator = &entity.User{Username: "op", Role: "operator"}
	customer = &entity.User{Username: "ana", Role: ""}
)

// stoppedJob runs one job into the given stop and returns the core ready for
// an operator's decision.
func stoppedJob(t *testing.T, errs map[string]error) (*Core, *fakeHolded, func() *entity.InvoiceJob) {
	t.Helper()
	ctx := context.Background()
	c, db, fake := invoiceSetup(t, errs)
	c.SetAuth(stubAuth{})
	c.enqueueInvoice(ctx, paidTx(3024), "ana")
	c.processInvoices(ctx)
	return c, fake, func() *entity.InvoiceJob { return jobOf(t, db) }
}

var (
	ambiguousCreate  = map[string]error{"invoice": &holded.Error{Op: "create invoice", Status: http.StatusBadGateway}}
	ambiguousPayment = map[string]error{"payment": &holded.Error{Op: "add payment", Err: errors.New("timeout")}}
	refusedContact   = map[string]error{"contact": &holded.Error{Op: "create contact", Status: 422, Body: "bad vat"}}
)

func TestResolveInvoiceJob(t *testing.T) {
	tests := []struct {
		name      string
		errs      map[string]error
		req       entity.InvoiceJobAction
		wantErr   string
		status    string // after the decision
		step      string
		holdedId  string
		calls     []string // all Holded calls, after one more processing pass
		finalStat string
	}{
		{
			name:   "found in Holded: continues from approve, no second invoice",
			errs:   ambiguousCreate,
			req:    entity.InvoiceJobAction{Action: entity.InvoiceActionRetry, HoldedInvoiceId: "inv-found"},
			status: entity.InvoiceJobPending, step: entity.InvoiceStepCreated, holdedId: "inv-found",
			calls:     []string{"contact", "invoice", "approve", "payment"},
			finalStat: entity.InvoiceJobDone,
		},
		{
			name:   "not in Holded: created again",
			errs:   ambiguousCreate,
			req:    entity.InvoiceJobAction{Action: entity.InvoiceActionRetry},
			status: entity.InvoiceJobPending, step: entity.InvoiceStepNew,
			calls:     []string{"contact", "invoice", "invoice", "approve", "payment"},
			finalStat: entity.InvoiceJobDone,
		},
		{
			name:   "payment registered by hand: closed",
			errs:   ambiguousPayment,
			req:    entity.InvoiceJobAction{Action: entity.InvoiceActionDone},
			status: entity.InvoiceJobDone, step: entity.InvoiceStepApproved, holdedId: "inv-1",
			calls:     []string{"contact", "invoice", "approve", "payment"},
			finalStat: entity.InvoiceJobDone,
		},
		{
			name:   "same Holded id is accepted",
			errs:   ambiguousPayment,
			req:    entity.InvoiceJobAction{Action: entity.InvoiceActionRetry, HoldedInvoiceId: "inv-1"},
			status: entity.InvoiceJobPending, step: entity.InvoiceStepApproved, holdedId: "inv-1",
			calls:     []string{"contact", "invoice", "approve", "payment", "payment"},
			finalStat: entity.InvoiceJobDone,
		},
		{
			name:    "another Holded id is refused",
			errs:    ambiguousPayment,
			req:     entity.InvoiceJobAction{Action: entity.InvoiceActionRetry, HoldedInvoiceId: "inv-other"},
			wantErr: "already has Holded invoice",
		},
		{
			name:   "refused data: skipped",
			errs:   refusedContact,
			req:    entity.InvoiceJobAction{Action: entity.InvoiceActionSkip},
			status: entity.InvoiceJobSkipped, step: entity.InvoiceStepNew,
			calls:     []string{"contact"},
			finalStat: entity.InvoiceJobSkipped,
		},
		{
			name:    "pending job cannot be resolved",
			errs:    map[string]error{"approve": &holded.Error{Op: "approve invoice", Status: 503}},
			req:     entity.InvoiceJobAction{Action: entity.InvoiceActionDone},
			wantErr: "only failed or needs_check",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c, fake, job := stoppedJob(t, tt.errs)
			before := *job()

			got, err := c.ResolveInvoiceJob(ctx, operator, 7001, &tt.req)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Equal(t, before, *job(), "a refused decision changes nothing")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.status, got.Status)
			assert.Equal(t, tt.step, got.Step)
			assert.Equal(t, tt.holdedId, got.HoldedInvoiceId)
			assert.Equal(t, 0, job().Attempt)
			assert.Contains(t, got.LastError, tt.req.Action+" by op")
			assert.Equal(t, *got, *job(), "the decision is stored")

			fake.errs = nil
			c.processInvoices(ctx)
			assert.Equal(t, tt.calls, fake.names())
			assert.Equal(t, tt.finalStat, job().Status)
		})
	}
}

func TestResolveInvoiceJobGuards(t *testing.T) {
	ctx := context.Background()
	retry := &entity.InvoiceJobAction{Action: entity.InvoiceActionRetry}

	c, _, job := stoppedJob(t, ambiguousCreate)
	_, err := c.ResolveInvoiceJob(ctx, customer, 7001, retry)
	assert.ErrorContains(t, err, "access denied")

	_, err = c.ResolveInvoiceJob(ctx, operator, 9999, retry)
	assert.ErrorIs(t, err, entity.ErrNotFound)

	// progress held in memory after a failed save: the stored step is stale
	c.invoiceUnsaved.Store(7001, "inv-lost")
	_, err = c.ResolveInvoiceJob(ctx, operator, 7001, retry)
	assert.ErrorContains(t, err, "restart")
	assert.Equal(t, entity.InvoiceJobNeedsCheck, job().Status)

	// a retried job gets a full set of attempts
	c.invoiceUnsaved.Delete(7001)
	_, err = c.ResolveInvoiceJob(ctx, operator, 7001, retry)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), job().NextAttemptTime, time.Minute)
}

func TestInvoiceJobActionBind(t *testing.T) {
	for _, tt := range []struct {
		action string
		ok     bool
	}{{"retry", true}, {" done ", true}, {"skip", true}, {"", false}, {"delete", false}} {
		a := entity.InvoiceJobAction{Action: tt.action, HoldedInvoiceId: " x "}
		err := a.Bind(nil)
		assert.Equal(t, tt.ok, err == nil, "action %q: %v", tt.action, err)
		assert.Equal(t, "x", a.HoldedInvoiceId)
	}
}

func TestListInvoiceJobs(t *testing.T) {
	ctx := context.Background()
	c, _, _ := stoppedJob(t, ambiguousCreate)

	_, err := c.ListInvoiceJobs(ctx, customer, false)
	assert.ErrorContains(t, err, "access denied")

	jobs, err := c.ListInvoiceJobs(ctx, operator, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, entity.InvoiceJobNeedsCheck, jobs[0].Status)

	_, err = c.ResolveInvoiceJob(ctx, operator, 7001, &entity.InvoiceJobAction{Action: entity.InvoiceActionDone})
	require.NoError(t, err)
	jobs, _ = c.ListInvoiceJobs(ctx, operator, false)
	assert.Empty(t, jobs, "closed jobs leave the problem list")
	jobs, _ = c.ListInvoiceJobs(ctx, operator, true)
	assert.Len(t, jobs, 1)
}
