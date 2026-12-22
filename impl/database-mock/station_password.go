package database_mock

import (
	"context"
	"evsys-back/entity"
	"time"
)

// SeedChargePoint makes a charge point id known to ChargePointExists.
func (db *MockDB) SeedChargePoint(id string) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.chargePointIds[id] = true
}

func (db *MockDB) ChargePointExists(_ context.Context, id string) (bool, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	return db.chargePointIds[id], nil
}

func (db *MockDB) GetStationPasswordTime(_ context.Context, id string) (*time.Time, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	credentials, ok := db.credentials[id]
	if !ok {
		return nil, nil
	}
	return &credentials.UpdatedAt, nil
}

func (db *MockDB) SaveChargePointCredentials(_ context.Context, credentials *entity.ChargePointCredentials) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.credentials[credentials.ChargePointId] = *credentials
	return nil
}

// ChargePointCredentials returns what is stored for a charge point.
func (db *MockDB) ChargePointCredentials(id string) (entity.ChargePointCredentials, bool) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	credentials, ok := db.credentials[id]
	return credentials, ok
}
