package store

import (
	"context"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func regexpQuote(s string) string { return regexp.QuoteMeta(s) }

// Job is a unit of scheduled background work.
type Job struct {
	ID         bson.ObjectID `bson:"_id,omitempty"`
	Type       string        `bson:"type"`
	Key        string        `bson:"key"`
	RunAt      time.Time     `bson:"runAt"`
	LeaseOwner string        `bson:"leaseOwner,omitempty"`
	LeaseUntil time.Time     `bson:"leaseUntil,omitempty"`
	Attempts   int           `bson:"attempts"`
	Payload    bson.M        `bson:"payload"`
	Status     string        `bson:"status"` // pending | running | done
	// Rerun is set by RequestJob while the job runs: it must run once more, right after this run.
	Rerun bool `bson:"rerun,omitempty"`
}

const (
	JobPending = "pending"
	JobRunning = "running"
	JobDone    = "done"
)

// UpsertJob creates or replaces the job with this key, so rescheduling
// replaces rather than duplicates.
func (s *Store) UpsertJob(ctx context.Context, key, typ string, runAt time.Time, payload bson.M) error {
	_, err := s.c("jobs").ReplaceOne(ctx, bson.D{{Key: "key", Value: key}}, Job{
		Type: typ, Key: key, RunAt: runAt.UTC(), Payload: payload, Status: JobPending,
	}, options.Replace().SetUpsert(true))
	return err
}

// RequestJob asks for one run of the job that starts from now on. A pending job is moved to now and a missing
// one is created. A running job keeps its lease and runs once more when it ends, however often it is requested.
func (s *Store) RequestJob(ctx context.Context, key, typ string) error {
	running := bson.D{{Key: "$eq", Value: bson.A{"$status", JobRunning}}}
	ifRunning := func(then, otherwise any) bson.D {
		return bson.D{{Key: "$cond", Value: bson.A{running, then, otherwise}}}
	}
	_, err := s.c("jobs").UpdateOne(ctx, bson.D{{Key: "key", Value: key}},
		mongo.Pipeline{{{Key: "$set", Value: bson.D{
			{Key: "type", Value: typ},
			{Key: "status", Value: ifRunning(JobRunning, JobPending)},
			{Key: "runAt", Value: ifRunning("$runAt", time.Now().UTC())},
			{Key: "attempts", Value: ifRunning("$attempts", 0)},
			{Key: "payload", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$payload", bson.D{{Key: "$literal", Value: bson.D{}}}}}}},
			{Key: "rerun", Value: ifRunning(true, "$$REMOVE")},
		}}}},
		options.UpdateOne().SetUpsert(true))
	return err
}

// EnsureJob creates the job if no job has this key yet; an existing one is
// left alone (even if it is running or scheduled for another time).
func (s *Store) EnsureJob(ctx context.Context, key, typ string, runAt time.Time) error {
	_, err := s.c("jobs").UpdateOne(ctx, bson.D{{Key: "key", Value: key}},
		bson.D{{Key: "$setOnInsert", Value: Job{Type: typ, Key: key, RunAt: runAt.UTC(), Payload: bson.M{}, Status: JobPending}}},
		options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) DeleteJob(ctx context.Context, key string) error {
	_, err := s.c("jobs").DeleteOne(ctx, bson.D{{Key: "key", Value: key}})
	return err
}

// ClaimDueJob atomically claims one due job (pending, or running with an
// expired lease) for `lease`. It returns ErrNotFound when nothing is due.
func (s *Store) ClaimDueJob(ctx context.Context, owner string, now time.Time, lease time.Duration) (*Job, error) {
	var j Job
	err := s.c("jobs").FindOneAndUpdate(ctx,
		bson.D{{Key: "runAt", Value: bson.D{{Key: "$lte", Value: now}}}, {Key: "$or", Value: bson.A{
			bson.D{{Key: "status", Value: JobPending}},
			bson.D{{Key: "status", Value: JobRunning}, {Key: "leaseUntil", Value: bson.D{{Key: "$lt", Value: now}}}},
		}}},
		bson.D{
			{Key: "$set", Value: bson.D{{Key: "status", Value: JobRunning}, {Key: "leaseOwner", Value: owner}, {Key: "leaseUntil", Value: now.Add(lease)}}},
			{Key: "$inc", Value: bson.D{{Key: "attempts", Value: 1}}},
			// The run that starts now answers every request made before it.
			{Key: "$unset", Value: bson.D{{Key: "rerun", Value: ""}}},
		},
		options.FindOneAndUpdate().SetSort(bson.D{{Key: "runAt", Value: 1}}).SetReturnDocument(options.After),
	).Decode(&j)
	if err != nil {
		return nil, mapErr(err)
	}
	return &j, nil
}

// RenewLease extends a held lease; false means the lease was lost.
func (s *Store) RenewLease(ctx context.Context, id bson.ObjectID, owner string, until time.Time) (bool, error) {
	res, err := s.c("jobs").UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "leaseOwner", Value: owner}, {Key: "status", Value: JobRunning}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "leaseUntil", Value: until}}}})
	return err == nil && res.MatchedCount == 1, err
}

// CompleteJob removes a finished one-shot job, or makes it due again when it was
// requested during the run (RequestJob), but only if still held by owner
// (a rescheduled job with the same key was replaced and must not be deleted).
func (s *Store) CompleteJob(ctx context.Context, id bson.ObjectID, owner string) error {
	res, err := s.c("jobs").DeleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "leaseOwner", Value: owner}, {Key: "rerun", Value: bson.D{{Key: "$ne", Value: true}}}})
	if err != nil || res.DeletedCount == 1 {
		return err
	}
	return s.RescheduleJob(ctx, id, owner, time.Now())
}

// RescheduleJob ends a successful run and schedules the next one at runAt, or
// now when the job was requested during the run. It does nothing when owner no
// longer holds the job.
func (s *Store) RescheduleJob(ctx context.Context, id bson.ObjectID, owner string, runAt time.Time) error {
	return s.releaseJob(ctx, id, owner, runAt, 0)
}

// ReleaseJob returns a failed job to pending to run again at retryAt, or now
// when it was requested during the run.
func (s *Store) ReleaseJob(ctx context.Context, id bson.ObjectID, owner string, retryAt time.Time) error {
	return s.releaseJob(ctx, id, owner, retryAt, "$attempts")
}

// releaseJob decides between runAt and now in the write itself, so a request made at the same moment is not lost.
func (s *Store) releaseJob(ctx context.Context, id bson.ObjectID, owner string, runAt time.Time, attempts any) error {
	_, err := s.c("jobs").UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "leaseOwner", Value: owner}},
		mongo.Pipeline{
			{{Key: "$set", Value: bson.D{
				{Key: "status", Value: JobPending},
				{Key: "runAt", Value: bson.D{{Key: "$cond", Value: bson.A{bson.D{{Key: "$eq", Value: bson.A{"$rerun", true}}}, time.Now().UTC(), runAt.UTC()}}}},
				{Key: "attempts", Value: attempts},
			}}},
			{{Key: "$unset", Value: bson.A{"leaseOwner", "leaseUntil", "rerun"}}},
		})
	return err
}

// AbandonJob returns a job interrupted by shutdown to pending without delay
// and without counting the attempt, so another replica can take it at once.
func (s *Store) AbandonJob(ctx context.Context, id bson.ObjectID, owner string) error {
	_, err := s.c("jobs").UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "leaseOwner", Value: owner}, {Key: "status", Value: JobRunning}},
		bson.D{
			{Key: "$set", Value: bson.D{{Key: "status", Value: JobPending}}},
			{Key: "$unset", Value: bson.D{{Key: "leaseOwner", Value: ""}, {Key: "leaseUntil", Value: ""}}},
			{Key: "$inc", Value: bson.D{{Key: "attempts", Value: -1}}},
		})
	return err
}
