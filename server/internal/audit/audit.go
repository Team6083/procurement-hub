// Package audit writes and reads the append-only audit log.
//
// By design this package exposes no update or delete operation.
package audit

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/team6083/procurement-hub/server/internal/domain"
)

const collection = "auditEvents"

type Log struct{ coll *mongo.Collection }

func New(db *mongo.Database) *Log { return &Log{coll: db.Collection(collection)} }

// SystemActor builds the actor string for background actors.
func SystemActor(job string) string { return "system:" + job }

// Record appends events. Pass a transaction context to make it atomic with
// the state change it describes. Events recorded in one call are one operation
// and share an operation id, so timelines can show them as one entry.
func (l *Log) Record(ctx context.Context, events ...domain.AuditEvent) error {
	if len(events) == 0 {
		return nil
	}
	docs := make([]any, len(events))
	now := time.Now().UTC()
	var op *bson.ObjectID
	if len(events) > 1 {
		id := bson.NewObjectID()
		op = &id
	}
	for i, e := range events {
		e.OperationID = op
		if e.At.IsZero() {
			e.At = now
		}
		docs[i] = e
	}
	_, err := l.coll.InsertMany(ctx, docs)
	return err
}

// Page is one page of audit events plus the cursor for the next page (nil at the end).
type Page struct {
	Events     []domain.AuditEvent
	NextCursor *bson.ObjectID
}

// order is the sort direction of the timelines: oldest first, or newest first.
func order(newestFirst bool) int {
	if newestFirst {
		return -1
	}
	return 1
}

// PageForObject returns an object's timeline, oldest first (or newest first).
func (l *Log) PageForObject(ctx context.Context, objectType, objectID string, after bson.ObjectID, limit int, newestFirst bool) (*Page, error) {
	return l.page(ctx, bson.D{{Key: "objectType", Value: objectType}, {Key: "objectId", Value: objectID}}, after, limit, order(newestFirst))
}

// PageForBatch returns a batch's timeline including its items' events, oldest first (or newest first).
func (l *Log) PageForBatch(ctx context.Context, batchID bson.ObjectID, after bson.ObjectID, limit int, newestFirst bool) (*Page, error) {
	return l.page(ctx, bson.D{{Key: "batchId", Value: batchID}}, after, limit, order(newestFirst))
}

// PageForTeam returns the team-wide log, newest first.
func (l *Log) PageForTeam(ctx context.Context, teamID bson.ObjectID, after bson.ObjectID, limit int) (*Page, error) {
	return l.page(ctx, bson.D{{Key: "teamIds", Value: teamID}}, after, limit, -1)
}

// page orders by _id (insertion order) so the cursor — the _id of the last
// returned event — is stable even when timestamps tie. A page never ends in the
// middle of an operation: it is extended past limit to the operation's last event.
func (l *Log) page(ctx context.Context, filter bson.D, after bson.ObjectID, limit, order int) (*Page, error) {
	if limit < 1 {
		limit = 50
	}
	from, to := "$gt", "$lte"
	if order < 0 {
		from, to = "$lt", "$gte"
	}
	// find returns the events of the timeline that match extra, in order (reversed for dir -1).
	find := func(extra bson.D, dir, n int) ([]domain.AuditEvent, error) {
		q := bson.D{{Key: "$and", Value: bson.A{filter, extra}}}
		cur, err := l.coll.Find(ctx, q, options.Find().SetSort(bson.D{{Key: "_id", Value: order * dir}}).SetLimit(int64(n)))
		if err != nil {
			return nil, err
		}
		evs := []domain.AuditEvent{}
		if err := cur.All(ctx, &evs); err != nil {
			return nil, err
		}
		return evs, nil
	}
	start := bson.D{}
	if !after.IsZero() {
		start = bson.D{{Key: "_id", Value: bson.D{{Key: from, Value: after}}}}
	}
	evs, err := find(start, 1, limit+1)
	if err != nil {
		return nil, err
	}
	if len(evs) <= limit {
		return &Page{Events: evs}, nil
	}
	evs = evs[:limit]
	// Concurrent operations can interleave, so extending the page may cut another one: repeat until none is cut.
	for {
		ops := bson.A{}
		for i := range evs {
			if evs[i].OperationID != nil {
				ops = append(ops, *evs[i].OperationID)
			}
		}
		if len(ops) == 0 {
			break
		}
		last := evs[len(evs)-1].ID
		end, err := find(bson.D{{Key: "operationId", Value: bson.D{{Key: "$in", Value: ops}}}, {Key: "_id", Value: bson.D{{Key: from, Value: last}}}}, -1, 1)
		if err != nil {
			return nil, err
		}
		if len(end) == 0 {
			break
		}
		more, err := find(bson.D{{Key: "_id", Value: bson.D{{Key: from, Value: last}, {Key: to, Value: end[0].ID}}}}, 1, 0)
		if err != nil {
			return nil, err
		}
		evs = append(evs, more...)
	}
	pg := &Page{Events: evs}
	last := evs[len(evs)-1].ID
	next, err := find(bson.D{{Key: "_id", Value: bson.D{{Key: from, Value: last}}}}, 1, 1)
	if err != nil {
		return nil, err
	}
	if len(next) > 0 {
		pg.NextCursor = &last
	}
	return pg, nil
}
