package database

import (
	"context"
	"evsys-back/entity"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Run as described in concurrency_test.go.

// TestStationPassword pins the document evsys reads: field names, types and
// the hash of a known password (sha256sum of it, not our own function).
func TestStationPassword(t *testing.T) {
	const knownPassword = "Kz7Kz7Kz7Kz7Kz7Kz7Kz"
	const knownHash = "2c7734ce6f9cd3167e7534e1d8e4fdb256342b79ab79942ad27d15a6ffe11a35"
	m := testMongo(t)
	ctx := context.Background()

	// the index of evsys migration 006
	_, err := m.col(collectionChargePointCredentials).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "charge_point_id", Value: 1}}, Options: options.Index().SetUnique(true)})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, m, collectionChargePoints, bson.M{"charge_point_id": "CP1", "access_level": 99})

	for id, want := range map[string]bool{"CP1": true, "cp1": false, "CP": false, ".*": false} {
		if got, err := m.ChargePointExists(ctx, id); err != nil || got != want {
			t.Errorf("ChargePointExists(%q) = %v, %v, want %v", id, got, err, want)
		}
	}
	if at, err := m.GetStationPasswordTime(ctx, "CP1"); at != nil || err != nil {
		t.Fatalf("no password yet: %v, %v", at, err)
	}

	t1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for i, password := range []string{"Yq7Yq7Yq7Yq7Yq7Yq7Yq", knownPassword} {
		at := t1.Add(time.Duration(i) * time.Hour)
		err = m.SaveChargePointCredentials(ctx, &entity.ChargePointCredentials{
			ChargePointId: "CP1", PasswordHash: entity.HashStationPassword(password), UpdatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.GetStationPasswordTime(ctx, "CP1"); err != nil || got == nil || !got.Equal(at) {
			t.Fatalf("time %v, %v, want %v", got, err, at)
		}
	}

	docs, err := findMany[bson.M](m, ctx, collectionChargePointCredentials, bson.D{})
	if err != nil || len(docs) != 1 {
		t.Fatalf("%d documents, %v, want 1", len(docs), err)
	}
	doc := docs[0]
	delete(doc, "_id")
	if len(doc) != 3 || doc["charge_point_id"] != "CP1" || doc["password_hash"] != knownHash ||
		doc["updated_at"] != primitive.NewDateTimeFromTime(t1.Add(time.Hour)) {
		t.Errorf("stored %v", doc)
	}
}
