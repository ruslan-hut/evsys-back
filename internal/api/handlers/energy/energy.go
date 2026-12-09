// Package energy serves the energy of the sites to the staff console:
// batteries, PV and grid read from gok-cs, next to the charging of EVSys.
// A site is addressed by an EVSys location id, or by the gok agent id or
// name for a site that serves no location.
package energy

import (
	"context"
	"errors"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
	"evsys-back/internal/lib/api/web"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

type Handler interface {
	EnergySites(ctx context.Context, user *entity.User) ([]*entity.EnergySite, error)
	EnergyNow(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.EnergyNow, error)
	EnergySeries(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.EnergySeries, error)
	EnergySummary(ctx context.Context, user *entity.User, q *entity.EnergyQuery, withBalance bool) (*entity.EnergySummary, error)
	BatterySessions(ctx context.Context, user *entity.User, q *entity.EnergyQuery) (*entity.BatterySessions, error)
}

func handlerLog(logger *slog.Logger, r *http.Request, user *entity.User) *slog.Logger {
	return web.Log(r.Context(), logger, "handlers.energy",
		slog.String("author", user.Username),
		slog.String("role", user.Role),
		slog.String("site", chi.URLParam(r, "id")),
	)
}

// status maps an error to the answer: a request out of range 400, the site
// unknown 404, gok-cs not answering 502, not configured 503, anything else
// (the database, say) 500.
func status(err error) int {
	switch {
	case errors.Is(err, entity.ErrEnergyQuery):
		return http.StatusBadRequest
	case errors.Is(err, entity.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, entity.ErrEnergyUnavailable):
		return http.StatusBadGateway
	case errors.Is(err, entity.ErrEnergyNotConfigured):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func query(r *http.Request) *entity.EnergyQuery {
	q := r.URL.Query()
	return &entity.EnergyQuery{
		Site:   chi.URLParam(r, "id"),
		From:   q.Get("from"),
		To:     q.Get("to"),
		Bucket: q.Get("bucket"),
	}
}

// Sites lists the gok sites and the locations they serve.
func Sites(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := cont.GetUser(r.Context())
		log := handlerLog(logger, r, user)
		data, err := h.EnergySites(r.Context(), user)
		if err != nil {
			web.Fail(w, r, log, status(err), "Failed to get energy sites", err)
			return
		}
		web.OK(w, r, log, "energy sites", data)
	}
}

// Now is a site's state now.
func Now(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := cont.GetUser(r.Context())
		log := handlerLog(logger, r, user)
		data, err := h.EnergyNow(r.Context(), user, query(r))
		if err != nil {
			web.Fail(w, r, log, status(err), "Failed to get site energy", err)
			return
		}
		web.OK(w, r, log, "energy now", data)
	}
}

// Series is a site's powers per interval, ?from&to&bucket=15m|1h|1d.
func Series(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := cont.GetUser(r.Context())
		log := handlerLog(logger, r, user)
		data, err := h.EnergySeries(r.Context(), user, query(r))
		if err != nil {
			web.Fail(w, r, log, status(err), "Failed to get energy series", err)
			return
		}
		web.OK(w, r, log, "energy series", data)
	}
}

// Summary is a site's energy totals over ?from&to, with the charging and its
// balance by source.
func Summary(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := cont.GetUser(r.Context())
		log := handlerLog(logger, r, user)
		data, err := h.EnergySummary(r.Context(), user, query(r), true)
		if err != nil {
			web.Fail(w, r, log, status(err), "Failed to get energy summary", err)
			return
		}
		web.OK(w, r, log, "energy summary", data)
	}
}

// Sessions are a site's battery sessions, ?from&to&limit&offset.
func Sessions(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := cont.GetUser(r.Context())
		log := handlerLog(logger, r, user)
		q := query(r)
		var err error
		if q.Limit, err = intParam(r, "limit"); err == nil {
			q.Offset, err = intParam(r, "offset")
		}
		if err != nil {
			web.Fail(w, r, log, http.StatusBadRequest, "Invalid parameter", err)
			return
		}
		data, err := h.BatterySessions(r.Context(), user, q)
		if err != nil {
			web.Fail(w, r, log, status(err), "Failed to get battery sessions", err)
			return
		}
		web.OK(w, r, log, "battery sessions", data)
	}
}

func intParam(r *http.Request, name string) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%s: expected a non-negative integer", name, raw)
	}
	return n, nil
}
