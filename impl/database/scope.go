package database

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// chargePointCond is the condition on charge_point_id that keeps a query to
// the given charge points. ok is false for nil, which restricts nothing; an
// empty, non-nil set matches no document. A single charge point stays an
// equality, the query the endpoints sent before locations existed.
func chargePointCond(ids []string) (cond any, ok bool) {
	if ids == nil {
		return nil, false
	}
	if len(ids) == 1 {
		return ids[0], true
	}
	return bson.D{{Key: "$in", Value: ids}}, true
}

// LocationChargePointIds returns the charge points assigned to a location -
// the location_id of the charge point, which the dashboard and concurrency
// reports join on as well. The result is never nil.
func (m *MongoDB) LocationChargePointIds(ctx context.Context, locationId string) ([]string, error) {
	opts := options.Find().SetProjection(bson.D{{Key: "charge_point_id", Value: 1}})
	cursor, err := m.col(collectionChargePoints).Find(ctx, bson.D{{Key: "location_id", Value: locationId}}, opts)
	if err != nil {
		return nil, m.findError(err)
	}
	var docs []struct {
		ChargePointId string `bson:"charge_point_id"`
	}
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	ids := make([]string, len(docs))
	for i, doc := range docs {
		ids[i] = doc.ChargePointId
	}
	return ids, nil
}
