package migrations

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// batchNumberPartial is 0003: a proposal draft has no batch number until it is
// submitted, so the unique (teamId, number) index must ignore batches without
// one. The old index is dropped (not there is fine) and the partial one created;
// creating it when it exists is a no-op, so a re-run after a failure is safe.
func batchNumberPartial(ctx context.Context, db *mongo.Database) error {
	c := db.Collection("batches")
	if err := c.Indexes().DropOne(ctx, "teamId_1_number_1"); err != nil {
		var ce mongo.CommandError
		if !errors.As(err, &ce) || (!ce.HasErrorCode(27) && !ce.HasErrorCode(26)) { // IndexNotFound, NamespaceNotFound
			return fmt.Errorf("drop index batches.teamId_1_number_1: %w", err)
		}
	}
	_, err := c.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: asc("teamId", "number"),
		Options: options.Index().SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: "number", Value: bson.D{{Key: "$exists", Value: true}}}}),
	})
	if err != nil {
		return fmt.Errorf("index on batches.teamId,number: %w", err)
	}
	return nil
}
