package database

import (
	"context"
	"evsys-back/entity"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ChargePointExists looks a charge point up by its exact id.
func (m *MongoDB) ChargePointExists(ctx context.Context, id string) (bool, error) {
	n, err := m.col(collectionChargePoints).CountDocuments(ctx,
		bson.D{{Key: "charge_point_id", Value: id}}, options.Count().SetLimit(1))
	return n > 0, err
}

// GetStationPasswordTime returns when the password of the charge point was
// set, nil if it has none. The hash is not read.
func (m *MongoDB) GetStationPasswordTime(ctx context.Context, id string) (*time.Time, error) {
	list, err := findMany[entity.ChargePointCredentials](m, ctx, collectionChargePointCredentials,
		bson.D{{Key: "charge_point_id", Value: id}},
		options.Find().SetLimit(1).SetProjection(bson.D{{Key: "updated_at", Value: 1}}))
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0].UpdatedAt, nil
}

// SaveChargePointCredentials sets or replaces the password hash of one charge
// point. evsys reads the document: its fields are a contract.
func (m *MongoDB) SaveChargePointCredentials(ctx context.Context, credentials *entity.ChargePointCredentials) error {
	_, err := m.col(collectionChargePointCredentials).UpdateOne(ctx,
		bson.D{{Key: "charge_point_id", Value: credentials.ChargePointId}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: "password_hash", Value: credentials.PasswordHash},
			{Key: "updated_at", Value: credentials.UpdatedAt},
		}}},
		options.Update().SetUpsert(true))
	return err
}
