package invoices

import (
	"context"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
	"evsys-back/internal/lib/api/web"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
)

// Jobs serves the invoice queue to operators.
type Jobs interface {
	ListInvoiceJobs(ctx context.Context, author *entity.User, all bool) ([]*entity.InvoiceJob, error)
	ResolveInvoiceJob(ctx context.Context, author *entity.User, transactionId int, req *entity.InvoiceJobAction) (*entity.InvoiceJob, error)
}

func jobsLog(logger *slog.Logger, r *http.Request, author *entity.User) *slog.Logger {
	return web.Log(r.Context(), logger, "handlers.invoices",
		slog.String("author", author.Username),
		slog.String("role", author.Role),
	)
}

// ListJobs returns the jobs that need an operator (failed, needs_check);
// ?all=true returns every job, newest first, at most 500.
func ListJobs(logger *slog.Logger, handler Jobs) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		author := cont.GetUser(r.Context())
		log := jobsLog(logger, r, author)

		all, _ := strconv.ParseBool(r.URL.Query().Get("all"))
		jobs, err := handler.ListInvoiceJobs(r.Context(), author, all)
		if err != nil {
			web.Fail(w, r, log, 400, "Failed to list invoice jobs", err)
			return
		}
		if jobs == nil {
			jobs = []*entity.InvoiceJob{}
		}
		web.OK(w, r, log.With(slog.Int("count", len(jobs))), "invoice jobs", jobs)
	}
}

// ResolveJob applies an operator's decision {action, holded_invoice_id} to a
// stopped job.
func ResolveJob(logger *slog.Logger, handler Jobs) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		author := cont.GetUser(r.Context())
		log := jobsLog(logger, r, author)

		transactionId, err := strconv.Atoi(chi.URLParam(r, "transactionId"))
		if err != nil || transactionId <= 0 {
			web.Fail(w, r, log, 400, "Invalid transaction id", err)
			return
		}
		log = log.With(slog.Int("transaction_id", transactionId))

		var req entity.InvoiceJobAction
		if err := render.Bind(r, &req); err != nil {
			web.Fail(w, r, log, 400, "Invalid invoice job action", err)
			return
		}
		log = log.With(slog.String("action", req.Action))
		job, err := handler.ResolveInvoiceJob(r.Context(), author, transactionId, &req)
		if err != nil {
			web.Fail(w, r, log, 0, "Failed to resolve invoice job", err)
			return
		}
		web.OK(w, r, log.With(slog.String("status", job.Status)), "invoice job resolved", job)
	}
}
