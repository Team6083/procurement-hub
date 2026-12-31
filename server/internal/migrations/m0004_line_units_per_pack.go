package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// lineUnitsPerPack is 0004: lines written before unitsPerPack existed count in
// item units, so they get 1. The items' computed quantities stay the same. Only
// lines without the field are touched, so a re-run is safe.
func lineUnitsPerPack(ctx context.Context, db *mongo.Database) error {
	_, err := db.Collection("vendorOrderLines").UpdateMany(ctx,
		bson.D{{Key: "unitsPerPack", Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "unitsPerPack", Value: 1}}}})
	if err != nil {
		return fmt.Errorf("set vendorOrderLines.unitsPerPack: %w", err)
	}
	return nil
}
