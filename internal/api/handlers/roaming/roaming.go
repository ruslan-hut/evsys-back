// Package roaming serves the roaming tariffs to the public page
// /roaming-tariff of evsys-front, which partner contracts refer to.
package roaming

import (
	"context"
	"errors"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/response"
	"evsys-back/internal/lib/api/web"
	"evsys-back/internal/lib/sl"
	"log/slog"
	"net/http"
)

type Handler interface {
	RoamingTariffs(ctx context.Context) ([]entity.RoamingTariff, error)
}

// Tariffs lists the roaming tariffs, without authorization. The cause of a
// failure is logged only: it names internal addresses.
func Tariffs(logger *slog.Logger, h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		log := web.Log(r.Context(), logger, "handlers.roaming")
		data, err := h.RoamingTariffs(r.Context())
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, entity.ErrRoamingNotConfigured) {
				status = http.StatusServiceUnavailable
			}
			// Info: the client logs each failed request to Nomadus as a
			// warning, and anyone can repeat this one
			log.Info("roaming tariffs not served", sl.Err(err))
			response.Render(w, r, status, 2001, "Roaming tariffs are temporarily unavailable")
			return
		}
		web.OK(w, r, log, "roaming tariffs", data)
	}
}
