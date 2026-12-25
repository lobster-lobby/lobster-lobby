package migrations

import (
	"context"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

func getTestMongoDB(t *testing.T) *repository.MongoDB {
	t.Helper()

	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		uri = os.Getenv("MONGODB_TEST_URI")
	}
	if uri == "" {
		t.Skip("skipping integration test: MONGODB_URI not set")
	}

	dbName := "ll_mig_test_" + bson.NewObjectID().Hex()
	db, err := repository.Connect(uri, dbName)
	if err != nil {
		t.Fatalf("could not connect to MongoDB (%s): %v", uri, err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.Database.Drop(ctx); err != nil {
			t.Errorf("failed to drop test database %s: %v", dbName, err)
		}
		db.Disconnect()
	})

	return db
}

func TestRecalculatePollOptionCountsMigration_Integration(t *testing.T) {
	db := getTestMongoDB(t)
	ctx := context.Background()

	pollsColl := db.Database.Collection("polls")
	votesColl := db.Database.Collection("poll_votes")

	pollID := bson.NewObjectID()
	optA := bson.NewObjectID()
	optB := bson.NewObjectID()
	userID := bson.NewObjectID()
	now := time.Now().UTC()

	// Seed pre-fix state: totalVotes=1 but option vote counts are 0,
	// with one existing poll_votes document selecting Option A.
	seedPoll := models.Poll{
		ID:         pollID,
		PolicyID:   bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "author",
		Question:   "Which option?",
		Options: []models.PollOption{
			{ID: optA, Text: "Option A", Votes: 0},
			{ID: optB, Text: "Option B", Votes: 0},
		},
		Status:     "active",
		CreatedAt:  now,
		UpdatedAt:  now,
		TotalVotes: 1,
	}
	if _, err := pollsColl.InsertOne(ctx, seedPoll); err != nil {
		t.Fatalf("seed poll failed: %v", err)
	}

	seedVote := models.PollVote{
		ID:        bson.NewObjectID(),
		PollID:    pollID,
		UserID:    userID,
		OptionIDs: []bson.ObjectID{optA},
		CreatedAt: now,
	}
	if _, err := votesColl.InsertOne(ctx, seedVote); err != nil {
		t.Fatalf("seed poll_vote failed: %v", err)
	}

	// Run migration via Runner first, then re-run Up directly to verify idempotency.
	applied, err := NewRunner(db.Database, All(), zap.NewNop()).Run(ctx)
	if err != nil {
		t.Fatalf("first migration run failed: %v", err)
	}
	if len(applied) != 1 || applied[0] != recalculatePollOptionCountsVersion {
		t.Fatalf("expected [%s] applied, got %v", recalculatePollOptionCountsVersion, applied)
	}

	if err := recalculatePollOptionCounts(ctx, db.Database); err != nil {
		t.Fatalf("second (idempotent) migration run failed: %v", err)
	}

	repo := repository.NewPollRepository(db)
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes failed: %v", err)
	}

	poll, err := repo.GetByID(ctx, pollID)
	if err != nil {
		t.Fatalf("GetByID after migration failed: %v", err)
	}
	if poll.TotalVotes != 1 || poll.Options[0].Votes != 1 || poll.Options[1].Votes != 0 {
		t.Fatalf("expected TotalVotes=1, options=[1,0] after migration; got TotalVotes=%d options=[%d,%d]",
			poll.TotalVotes, poll.Options[0].Votes, poll.Options[1].Votes)
	}

	voteCount, err := votesColl.CountDocuments(ctx, bson.M{"pollId": pollID})
	if err != nil {
		t.Fatalf("CountDocuments failed: %v", err)
	}
	if voteCount != 1 {
		t.Fatalf("expected poll_votes count to remain 1, got %d", voteCount)
	}

	// Change vote from Option A to Option B: A must drop to 0 (not -1), B must be 1.
	updated, err := repo.Vote(ctx, pollID, userID, []bson.ObjectID{optB})
	if err != nil {
		t.Fatalf("Vote (change A -> B) failed: %v", err)
	}
	if updated.TotalVotes != 1 || updated.Options[0].Votes != 0 || updated.Options[1].Votes != 1 {
		t.Fatalf("expected TotalVotes=1, options=[0,1] after A->B; got TotalVotes=%d options=[%d,%d]",
			updated.TotalVotes, updated.Options[0].Votes, updated.Options[1].Votes)
	}

	// Vote for Option B again (same option): B must stay 1 (not 0).
	updated, err = repo.Vote(ctx, pollID, userID, []bson.ObjectID{optB})
	if err != nil {
		t.Fatalf("Vote (repeat B) failed: %v", err)
	}
	if updated.TotalVotes != 1 || updated.Options[0].Votes != 0 || updated.Options[1].Votes != 1 {
		t.Fatalf("expected TotalVotes=1, options=[0,1] after repeat B; got TotalVotes=%d options=[%d,%d]",
			updated.TotalVotes, updated.Options[0].Votes, updated.Options[1].Votes)
	}
}
