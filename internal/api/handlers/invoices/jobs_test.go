package invoices

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"

	"github.com/go-chi/chi/v5"
)

type stubJobs struct {
	all   bool
	txId  int
	req   *entity.InvoiceJobAction
	err   error
	calls int
}

func (s *stubJobs) ListInvoiceJobs(_ context.Context, _ *entity.User, all bool) ([]*entity.InvoiceJob, error) {
	s.calls++
	s.all = all
	return nil, s.err
}

func (s *stubJobs) ResolveInvoiceJob(_ context.Context, _ *entity.User, id int, req *entity.InvoiceJobAction) (*entity.InvoiceJob, error) {
	s.calls++
	s.txId, s.req = id, req
	if s.err != nil {
		return nil, s.err
	}
	return &entity.InvoiceJob{TransactionId: id, Status: entity.InvoiceJobPending}, nil
}

func serve(h *stubJobs, method, target, body string) *httptest.ResponseRecorder {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := chi.NewRouter()
	r.Get("/invoice/jobs", ListJobs(log, h))
	r.Post("/invoice/jobs/{transactionId}/resolve", ResolveJob(log, h))
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(cont.PutUser(req.Context(), &entity.User{Username: "op", Role: "operator"}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestListJobs(t *testing.T) {
	h := &stubJobs{}
	w := serve(h, http.MethodGet, "/invoice/jobs", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" || h.all {
		t.Fatalf("problems list: %d %q all=%v", w.Code, w.Body.String(), h.all)
	}
	serve(h, http.MethodGet, "/invoice/jobs?all=true", "")
	if !h.all {
		t.Fatal("all=true not passed")
	}
}

func TestResolveJob(t *testing.T) {
	tests := []struct {
		name, target, body string
		err                error
		code, calls        int
	}{
		{"ok", "/invoice/jobs/7001/resolve", `{"action":"retry","holded_invoice_id":"h-1"}`, nil, 200, 1},
		{"bad id", "/invoice/jobs/abc/resolve", `{"action":"retry"}`, nil, 400, 0},
		{"bad action", "/invoice/jobs/7001/resolve", `{"action":"delete"}`, nil, 400, 0},
		{"no job", "/invoice/jobs/7001/resolve", `{"action":"done"}`, fmt.Errorf("job %w", entity.ErrNotFound), 404, 1},
		{"refused", "/invoice/jobs/7001/resolve", `{"action":"done"}`, fmt.Errorf("invoice job is pending"), 400, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &stubJobs{err: tt.err}
			w := serve(h, http.MethodPost, tt.target, tt.body)
			if w.Code != tt.code || h.calls != tt.calls {
				t.Fatalf("code %d calls %d, want %d %d: %s", w.Code, h.calls, tt.code, tt.calls, w.Body.String())
			}
			if tt.name != "ok" {
				return
			}
			var job entity.InvoiceJob
			if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil || job.TransactionId != 7001 {
				t.Fatalf("body %s: %v", w.Body.String(), err)
			}
			if h.txId != 7001 || h.req.Action != "retry" || h.req.HoldedInvoiceId != "h-1" {
				t.Fatalf("passed %d %+v", h.txId, h.req)
			}
		})
	}
}
