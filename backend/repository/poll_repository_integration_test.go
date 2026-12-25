package repository

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
)

func TestPollRepository_VoteIncrementsAndReplacesOptionCounts(t *testing.T) {
	db := getTestDB(t)
	repo := NewPollRepository(db)
	ctx := context.Background()

	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes failed: %v", err)
	}

	poll, err := repo.Create(ctx, &models.Poll{
		PolicyID:    bson.NewObjectID(),
		AuthorID:    bson.NewObjectID(),
		AuthorName:  "tester",
		Question:    "Which option do you prefer?",
		MultiSelect: true,
		Options: []models.PollOption{
			{Text: "Option A"},
			{Text: "Option B"},
		},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if len(poll.Options) != 2 || poll.Options[0].ID.IsZero() || poll.Options[1].ID.IsZero() {
		t.Fatalf("expected 2 options with generated IDs, got %+v", poll.Options)
	}

	optA := poll.Options[0].ID
	optB := poll.Options[1].ID
	user1 := bson.NewObjectID()
	user2 := bson.NewObjectID()

	// Cast initial vote for Option A.
	if _, err := repo.Vote(ctx, poll.ID, user1, []bson.ObjectID{optA}); err != nil {
		t.Fatalf("Vote (initial) failed: %v", err)
	}

	reloaded, err := repo.GetByID(ctx, poll.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if reloaded.TotalVotes != 1 {
		t.Fatalf("expected TotalVotes=1, got %d", reloaded.TotalVotes)
	}
	if reloaded.Options[0].Votes != 1 || reloaded.Options[1].Votes != 0 {
		t.Fatalf("expected option votes [1, 0], got [%d, %d]", reloaded.Options[0].Votes, reloaded.Options[1].Votes)
	}

	// Change user1's vote from Option A to Option B.
	if _, err := repo.Vote(ctx, poll.ID, user1, []bson.ObjectID{optB}); err != nil {
		t.Fatalf("Vote (change) failed: %v", err)
	}

	reloaded, err = repo.GetByID(ctx, poll.ID)
	if err != nil {
		t.Fatalf("GetByID after change failed: %v", err)
	}
	if reloaded.TotalVotes != 1 {
		t.Fatalf("expected TotalVotes=1 after vote change, got %d", reloaded.TotalVotes)
	}
	if reloaded.Options[0].Votes != 0 || reloaded.Options[1].Votes != 1 {
		t.Fatalf("expected option votes [0, 1] after change, got [%d, %d]", reloaded.Options[0].Votes, reloaded.Options[1].Votes)
	}

	userVote := repo.GetUserVote(ctx, poll.ID, user1)
	if userVote == nil || len(userVote.OptionIDs) != 1 || userVote.OptionIDs[0] != optB {
		t.Fatalf("expected user1 vote to be [%s], got %+v", optB.Hex(), userVote)
	}

	// Second user votes for both options.
	if _, err := repo.Vote(ctx, poll.ID, user2, []bson.ObjectID{optA, optB}); err != nil {
		t.Fatalf("Vote (user2 multi-select) failed: %v", err)
	}

	reloaded, err = repo.GetByID(ctx, poll.ID)
	if err != nil {
		t.Fatalf("GetByID after user2 vote failed: %v", err)
	}
	if reloaded.TotalVotes != 2 {
		t.Fatalf("expected TotalVotes=2, got %d", reloaded.TotalVotes)
	}
	if reloaded.Options[0].Votes != 1 || reloaded.Options[1].Votes != 2 {
		t.Fatalf("expected option votes [1, 2], got [%d, %d]", reloaded.Options[0].Votes, reloaded.Options[1].Votes)
	}

	// Deleting the poll also removes associated vote records.
	if err := repo.Delete(ctx, poll.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if got := repo.GetUserVote(ctx, poll.ID, user1); got != nil {
		t.Fatalf("expected user1 vote to be deleted with poll, got %+v", got)
	}
	if got := repo.GetUserVote(ctx, poll.ID, user2); got != nil {
		t.Fatalf("expected user2 vote to be deleted with poll, got %+v", got)
	}
}
