package database

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// backLogTTL is how long back_log keeps a record.
const backLogTTL = 30 * 24 * time.Hour

// WriteBackLog inserts a backend log record into back_log.
func (m *MongoDB) WriteBackLog(ctx context.Context, msg *entity.LogMessage) error {
	_, err := m.col(collectionBackLog).InsertOne(ctx, msg)
	return err
}

// EnsureBackLogIndexes creates the TTL index that keeps back_log at
// backLogTTL. Safe to call on every start.
func (m *MongoDB) EnsureBackLogIndexes(ctx context.Context) error {
	_, err := m.col(collectionBackLog).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "timestamp", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(int32(backLogTTL.Seconds())),
	})
	if err != nil {
		return fmt.Errorf("back_log ttl index: %w", err)
	}
	return nil
}
