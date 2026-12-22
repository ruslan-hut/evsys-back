package database_mock

import (
	"context"
	"evsys-back/entity"
	"time"
)

// SeedChargePoint stores a charge point.
func (db *MockDB) SeedChargePoint(cp *entity.ChargePoint) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.chargePoints[cp.Id] = cp
}

func (db *MockDB) ChargePointExists(_ context.Context, id string) (bool, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	_, ok := db.chargePoints[id]
	return ok, nil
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
