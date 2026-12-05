package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// vendorPartbookCompany is 0002: a partial unique index so a partbook company
// is linked to at most one vendor. Vendors without a link omit the field and
// never collide. Creating an existing identical index is a no-op.
func vendorPartbookCompany(ctx context.Context, db *mongo.Database) error {
	_, err := db.Collection("vendors").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: asc("partbookCompanyId"),
		Options: options.Index().SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: "partbookCompanyId", Value: bson.D{{Key: "$type", Value: "string"}}}}),
	})
	if err != nil {
		return fmt.Errorf("index on vendors.partbookCompanyId: %w", err)
	}
	return nil
}
