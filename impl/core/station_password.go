package core

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"log/slog"
	"time"
)

// GetStationPasswordStatus tells whether the charge point has a password and
// when it was set (admin only).
func (c *Core) GetStationPasswordStatus(ctx context.Context, author *entity.User, id string) (*entity.StationPasswordStatus, error) {
	if err := c.requireStation(ctx, author, id); err != nil {
		return nil, err
	}
	updatedAt, err := c.repo.GetStationPasswordTime(ctx, id)
	if err != nil {
		return nil, err
	}
	return &entity.StationPasswordStatus{ChargePointId: id, IsSet: updatedAt != nil, UpdatedAt: updatedAt}, nil
}

// SetStationPassword sets or replaces the password of the charge point (admin
// only). evsys picks it up within a minute; an open connection stays.
func (c *Core) SetStationPassword(ctx context.Context, author *entity.User, id, password string) (*entity.StationPasswordStatus, error) {
	if err := c.requireAdmin(author); err != nil {
		return nil, err
	}
	if err := entity.ValidateStationPassword(password); err != nil {
		return nil, err
	}
	if err := c.requireStation(ctx, author, id); err != nil {
		return nil, err
	}
	// MongoDB keeps milliseconds: answer with the time a later read returns
	now := time.Now().UTC().Truncate(time.Millisecond)
	err := c.repo.SaveChargePointCredentials(ctx, &entity.ChargePointCredentials{
		ChargePointId: id,
		PasswordHash:  entity.HashStationPassword(password),
		UpdatedAt:     now,
	})
	if err != nil {
		return nil, err
	}
	c.log.With(
		slog.String("user", author.Username),
		slog.String("charge_point_id", id),
	).Info("station password changed")
	return &entity.StationPasswordStatus{ChargePointId: id, IsSet: true, UpdatedAt: &now}, nil
}

func (c *Core) requireStation(ctx context.Context, author *entity.User, id string) error {
	if err := c.requireAdmin(author); err != nil {
		return err
	}
	exists, err := c.repo.ChargePointExists(ctx, id)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("charge point %w", entity.ErrNotFound)
	}
	return nil
}
