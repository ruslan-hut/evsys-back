package database

import (
	"context"
	"evsys-back/entity"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

func TestBackLog(t *testing.T) {
	m := testMongo(t)
	ctx := context.Background()

	if err := m.EnsureBackLogIndexes(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureBackLogIndexes(ctx); err != nil {
		t.Fatalf("creating the index again: %v", err)
	}

	cursor, err := m.col(collectionBackLog).Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var indexes []bson.M
	if err = cursor.All(ctx, &indexes); err != nil {
		t.Fatal(err)
	}
	var ttl any
	for _, ix := range indexes {
		if v, ok := ix["expireAfterSeconds"]; ok {
			ttl = v
		}
	}
	if ttl != int32(backLogTTL.Seconds()) {
		t.Fatalf("expireAfterSeconds = %v, want %d", ttl, int32(backLogTTL.Seconds()))
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	msg := &entity.LogMessage{Time: now.Format("02-01-2006 15:04:05"), Level: entity.LogLevelError, Category: "impl.core", Text: "boom error=x", Timestamp: now}
	if err = m.WriteBackLog(ctx, msg); err != nil {
		t.Fatal(err)
	}
	from := now.Add(-time.Minute)
	raw, err := m.ReadLog(ctx, "back", &entity.LogFilter{From: &from})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := raw.([]entity.LogMessage)
	if !ok || len(got) != 1 {
		t.Fatalf("read back %T %v", raw, raw)
	}
	if got[0] != *msg {
		t.Fatalf("got %+v, want %+v", got[0], *msg)
	}

	old := &entity.LogMessage{Level: "error", Text: "old", Timestamp: now}
	if err = m.WriteBackLog(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err = m.WriteBackLog(ctx, &entity.LogMessage{Level: entity.LogLevelWarn, Text: "warn", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	raw, err = m.ReadLog(ctx, "back", &entity.LogFilter{From: &from, Levels: []string{entity.LogLevelError, "error"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := raw.([]entity.LogMessage); len(got) != 2 {
		t.Fatalf("levels filter: %d records, want 2", len(got))
	}
}
