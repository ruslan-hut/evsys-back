package database

import (
	"context"
	"evsys-back/entity"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// locationFilterStages restricts transactions to the charge points of one
// location. With no location it adds nothing, so the network totals keep the
// charge points that are not assigned to any location.
func locationFilterStages(locationId string) []bson.D {
	if locationId == "" {
		return nil
	}
	return []bson.D{
		{{Key: "$lookup", Value: bson.D{
			{Key: "from", Value: collectionChargePoints},
			{Key: "localField", Value: "charge_point_id"},
			{Key: "foreignField", Value: "charge_point_id"},
			{Key: "as", Value: "cp"},
		}}},
		{{Key: "$match", Value: bson.D{{Key: "cp.location_id", Value: locationId}}}},
	}
}

// dashboardTotalsPipeline counts the sessions finished within [from, to] that
// delivered energy, and sums that energy - the rule of the statistics reports,
// without their user group filter.
func dashboardTotalsPipeline(from, to time.Time, locationId string) mongo.Pipeline {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.D{
			{Key: "time_stop", Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lte", Value: to}}},
			{Key: "$expr", Value: bson.D{{Key: "$gt", Value: bson.A{"$meter_stop", "$meter_start"}}}},
		}}},
	}
	pipeline = append(pipeline, locationFilterStages(locationId)...)
	return append(pipeline,
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: nil},
			{Key: "transactions", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "energy_wh", Value: bson.D{{Key: "$sum", Value: bson.D{
				{Key: "$subtract", Value: bson.A{"$meter_stop", "$meter_start"}},
			}}}},
		}}},
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "_id", Value: 0},
			{Key: "transactions", Value: 1},
			{Key: "energy_wh", Value: toLong("$energy_wh")},
		}}},
	)
}

// DashboardTotals returns the count and energy of sessions finished within
// [from, to], at one location or across the network.
func (m *MongoDB) DashboardTotals(ctx context.Context, from, to time.Time, locationId string) (*entity.DashboardTotals, error) {
	rows, err := aggregateMany[entity.DashboardTotals](m, ctx, collectionTransactions, dashboardTotalsPipeline(from, to, locationId))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return &entity.DashboardTotals{}, nil
	}
	return &rows[0], nil
}

// liveSamplesPipeline reads the samples of running sessions. evsys keeps them
// in meter_values while a session runs and moves them onto the transaction
// only when it stops, so without these the load of the last minutes - the part
// an operator looks at - would be missing. The output has the shape of the
// unwound transaction samples it is merged with.
func liveSamplesPipeline(from, to time.Time, locationId string) bson.A {
	pipeline := bson.A{
		bson.D{{Key: "$match", Value: bson.D{
			{Key: "power_rate", Value: bson.D{{Key: "$gt", Value: 0}}},
			{Key: "time", Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lte", Value: to}}},
		}}},
	}
	if locationId != "" {
		pipeline = append(pipeline,
			bson.D{{Key: "$lookup", Value: bson.D{
				{Key: "from", Value: collectionTransactions},
				{Key: "localField", Value: "transaction_id"},
				{Key: "foreignField", Value: "transaction_id"},
				{Key: "as", Value: "tx"},
			}}},
			bson.D{{Key: "$addFields", Value: bson.D{
				{Key: "charge_point_id", Value: bson.D{{Key: "$arrayElemAt", Value: bson.A{"$tx.charge_point_id", 0}}}},
			}}},
		)
		for _, stage := range locationFilterStages(locationId) {
			pipeline = append(pipeline, stage)
		}
	}
	return append(pipeline, bson.D{{Key: "$project", Value: bson.D{
		{Key: "_id", Value: 0},
		{Key: "transaction_id", Value: 1},
		{Key: "power_rate", Value: 1},
		{Key: "time", Value: 1},
	}}})
}

// locationLoadPipeline reconstructs the concurrent draw per minute the same
// way the power timeline does - one value per session-minute, summed across
// sessions - and buckets it. Samples come from finished sessions and from the
// running ones; a sample present in both collapses in the per-minute $max. The
// mean divides by the bucket length rather than by the minutes that had
// samples, so an idle stretch pulls it down the way it does on a meter.
func locationLoadPipeline(from, to time.Time, locationId string, bucketMinutes int) mongo.Pipeline {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.D{
			{Key: "is_finished", Value: true},
			{Key: "time_start", Value: bson.D{{Key: "$lte", Value: to}}},
			{Key: "time_stop", Value: bson.D{{Key: "$gte", Value: from}}},
		}}},
	}
	pipeline = append(pipeline, locationFilterStages(locationId)...)
	return append(pipeline,
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "transaction_id", Value: 1},
			{Key: "meter_values.power_rate", Value: 1},
			{Key: "meter_values.time", Value: 1},
		}}},
		bson.D{{Key: "$unwind", Value: "$meter_values"}},
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "_id", Value: 0},
			{Key: "transaction_id", Value: 1},
			{Key: "power_rate", Value: "$meter_values.power_rate"},
			{Key: "time", Value: "$meter_values.time"},
		}}},
		bson.D{{Key: "$unionWith", Value: bson.D{
			{Key: "coll", Value: collectionMeterValues},
			{Key: "pipeline", Value: liveSamplesPipeline(from, to, locationId)},
		}}},
		// $dateTrunc on a non-date aborts the aggregation, hence the $type guard.
		bson.D{{Key: "$match", Value: bson.D{
			{Key: "power_rate", Value: bson.D{{Key: "$gt", Value: 0}}},
			{Key: "time", Value: bson.D{
				{Key: "$type", Value: "date"},
				{Key: "$gte", Value: from},
				{Key: "$lte", Value: to},
			}},
		}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{
				{Key: "txn", Value: "$transaction_id"},
				{Key: "minute", Value: bson.D{{Key: "$dateTrunc", Value: bson.D{
					{Key: "date", Value: "$time"},
					{Key: "unit", Value: "minute"},
				}}}},
			}},
			{Key: "power", Value: bson.D{{Key: "$max", Value: "$power_rate"}}},
		}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$_id.minute"},
			{Key: "site_power", Value: bson.D{{Key: "$sum", Value: "$power"}}},
		}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{{Key: "$dateTrunc", Value: bson.D{
				{Key: "date", Value: "$_id"},
				{Key: "unit", Value: "minute"},
				{Key: "binSize", Value: bucketMinutes},
			}}}},
			{Key: "power_sum", Value: bson.D{{Key: "$sum", Value: "$site_power"}}},
			{Key: "max_power", Value: bson.D{{Key: "$max", Value: "$site_power"}}},
		}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: 1}}}},
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "_id", Value: 0},
			{Key: "time", Value: "$_id"},
			{Key: "power_w", Value: bson.D{{Key: "$divide", Value: bson.A{toDouble("$power_sum"), bucketMinutes}}}},
			{Key: "max_power_w", Value: toDouble("$max_power")},
		}}},
	)
}

// LocationLoad returns the site draw within [from, to] in buckets of
// bucketMinutes, oldest first.
func (m *MongoDB) LocationLoad(ctx context.Context, from, to time.Time, locationId string, bucketMinutes int) ([]entity.LoadPoint, error) {
	return aggregateMany[entity.LoadPoint](m, ctx, collectionTransactions,
		locationLoadPipeline(from, to, locationId, bucketMinutes),
		options.Aggregate().SetAllowDiskUse(true))
}
