package locations

import (
	"context"
	"encoding/json"
	"errors"
	"evsys-back/entity"
	"evsys-back/internal/lib/api/cont"
	"evsys-back/internal/lib/api/response"
	"evsys-back/internal/lib/api/web"
	"evsys-back/internal/lib/sl"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// maxPasswordBody bounds the request body, in bytes.
const maxPasswordBody = 1024

type StationPasswords interface {
	GetStationPasswordStatus(ctx context.Context, author *entity.User, id string) (*entity.StationPasswordStatus, error)
	SetStationPassword(ctx context.Context, author *entity.User, id, password string) (*entity.StationPasswordStatus, error)
}

// PasswordStatus handles GET /point/{id}/password.
func PasswordStatus(logger *slog.Logger, handler StationPasswords) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		id := chi.URLParam(r, "id")
		log := passwordLog(r, logger, user, id)

		data, err := handler.GetStationPasswordStatus(ctx, user, id)
		if err != nil {
			passwordFail(w, r, log, "Failed to get station password status", err)
			return
		}
		web.OK(w, r, log, "station password status", data)
	}
}

// PasswordSet handles PUT /point/{id}/password. Nothing of the body may reach
// the log or the answer, so a decoding error is replaced with a general text:
// the original can quote the input.
func PasswordSet(logger *slog.Logger, handler StationPasswords) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := cont.GetUser(ctx)
		id := chi.URLParam(r, "id")
		log := passwordLog(r, logger, user, id)

		var req entity.StationPasswordRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPasswordBody)).Decode(&req); err != nil {
			web.Fail(w, r, log, http.StatusBadRequest, "Failed to set station password",
				errors.New("request body is not valid"))
			return
		}

		data, err := handler.SetStationPassword(ctx, user, id, req.Password)
		if err != nil {
			passwordFail(w, r, log, "Failed to set station password", err)
			return
		}
		web.OK(w, r, log, "station password set", data)
	}
}

func passwordLog(r *http.Request, logger *slog.Logger, user *entity.User, id string) *slog.Logger {
	return web.Log(r.Context(), logger, "handlers.locations.password",
		slog.String("user", user.Username),
		slog.String("id", id),
	)
}

// passwordFail answers 404 for an unknown charge point and 400 for a password
// that breaks the rules; anything else is ours, and its cause stays in the log.
func passwordFail(w http.ResponseWriter, r *http.Request, log *slog.Logger, msg string, err error) {
	if errors.Is(err, entity.ErrNotFound) || errors.Is(err, entity.ErrStationPassword) {
		web.Fail(w, r, log, 0, msg, err)
		return
	}
	log.With(sl.Err(err)).Error(msg)
	response.Render(w, r, http.StatusInternalServerError, 2001, msg)
}
