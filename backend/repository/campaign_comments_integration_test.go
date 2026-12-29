package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
)

// getTestDB returns a MongoDB connection to an isolated, uniquely named
// database that is dropped automatically when the test finishes.
// When MONGODB_URI (or MONGODB_TEST_URI) is set (e.g. in CI), connection
// failures fail the test instead of skipping.
func getTestDB(t *testing.T) *MongoDB {
	t.Helper()

	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		uri = os.Getenv("MONGODB_TEST_URI")
	}
	requireMongo := uri != ""
	if uri == "" {
		uri = "mongodb://localhost:27017"
	}

	dbName := "ll_test_" + bson.NewObjectID().Hex()
	db, err := Connect(uri, dbName)
	if err != nil {
		if requireMongo {
			t.Fatalf("could not connect to MongoDB (%s): %v", uri, err)
		}
		t.Skipf("skipping integration test: could not connect to MongoDB: %v", err)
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

func TestCampaignCommentRepository_Create(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	campaignID := bson.NewObjectID()
	authorID := bson.NewObjectID()

	comment := &models.CampaignComment{
		CampaignID: campaignID,
		AuthorID:   authorID,
		AuthorName: "testuser",
		Body:       "This is a test comment",
	}

	err := repo.Create(ctx, comment)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	if comment.ID.IsZero() {
		t.Error("expected ID to be set after Create")
	}
	if comment.Votes != 0 {
		t.Errorf("expected votes to be 0, got %d", comment.Votes)
	}
	if comment.CreatedAt.IsZero() {
		t.Error("expected CreatedAt to be set")
	}
}

func TestCampaignCommentRepository_GetByID(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	campaignID := bson.NewObjectID()
	authorID := bson.NewObjectID()

	comment := &models.CampaignComment{
		CampaignID: campaignID,
		AuthorID:   authorID,
		AuthorName: "testuser",
		Body:       "Test comment for GetByID",
	}

	err := repo.Create(ctx, comment)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Test GetByID
	found, err := repo.GetByID(ctx, comment.ID.Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if found == nil {
		t.Fatal("expected comment to be found")
	}
	if found.Body != "Test comment for GetByID" {
		t.Errorf("expected body %q, got %q", "Test comment for GetByID", found.Body)
	}

	// Test GetByID with non-existent ID
	notFound, err := repo.GetByID(ctx, bson.NewObjectID().Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if notFound != nil {
		t.Error("expected nil for non-existent comment")
	}
}

func TestCampaignCommentRepository_ListByCampaign(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	campaignID := bson.NewObjectID()
	otherCampaignID := bson.NewObjectID()
	authorID := bson.NewObjectID()

	// Create comments with explicit timestamps to avoid timing-dependent sleeps
	baseTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		comment := &models.CampaignComment{
			CampaignID: campaignID,
			AuthorID:   authorID,
			AuthorName: "testuser",
			Body:       "Comment " + string(rune('A'+i)),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		if err := repo.Create(ctx, comment); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
	}

	// Create comment for different campaign
	otherComment := &models.CampaignComment{
		CampaignID: otherCampaignID,
		AuthorID:   authorID,
		AuthorName: "testuser",
		Body:       "Other campaign comment",
	}
	if err := repo.Create(ctx, otherComment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// List comments for our campaign
	opts := CampaignCommentListOpts{
		CampaignID: campaignID.Hex(),
		Sort:       "newest",
	}
	comments, err := repo.ListByCampaign(ctx, opts)
	if err != nil {
		t.Fatalf("ListByCampaign failed: %v", err)
	}

	if len(comments) != 3 {
		t.Fatalf("expected 3 comments, got %d", len(comments))
	}

	// Verify sorted by newest first (C, B, A)
	if comments[0].Body != "Comment C" || comments[1].Body != "Comment B" || comments[2].Body != "Comment A" {
		t.Errorf("expected newest-first order [Comment C, Comment B, Comment A], got [%s, %s, %s]",
			comments[0].Body, comments[1].Body, comments[2].Body)
	}
	if !comments[0].CreatedAt.After(comments[1].CreatedAt) || !comments[1].CreatedAt.After(comments[2].CreatedAt) {
		t.Error("expected strictly descending CreatedAt timestamps")
	}
}

func TestCampaignCommentRepository_Update(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	initialTime := time.Now().UTC().Add(-1 * time.Minute).Truncate(time.Millisecond)
	comment := &models.CampaignComment{
		CampaignID: bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "testuser",
		Body:       "Original body",
		CreatedAt:  initialTime,
		UpdatedAt:  initialTime,
	}

	if err := repo.Create(ctx, comment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Update the comment
	updates := bson.M{"body": "Updated body"}
	updated, err := repo.Update(ctx, comment.ID.Hex(), updates)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	if updated.Body != "Updated body" {
		t.Errorf("expected body %q, got %q", "Updated body", updated.Body)
	}
	if !updated.UpdatedAt.After(comment.UpdatedAt) {
		t.Errorf("expected UpdatedAt (%v) to be after initial timestamp (%v)", updated.UpdatedAt, comment.UpdatedAt)
	}
}

func TestCampaignCommentRepository_Delete(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	comment := &models.CampaignComment{
		CampaignID: bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "testuser",
		Body:       "Comment to delete",
	}

	if err := repo.Create(ctx, comment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Delete the comment
	if err := repo.Delete(ctx, comment.ID.Hex()); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	// Verify it's deleted
	found, err := repo.GetByID(ctx, comment.ID.Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if found != nil {
		t.Error("expected comment to be deleted")
	}
}

func TestCampaignCommentRepository_ToggleVote(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	comment := &models.CampaignComment{
		CampaignID: bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "testuser",
		Body:       "Comment for voting",
	}

	if err := repo.Create(ctx, comment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	userID := bson.NewObjectID().Hex()

	// Test upvote
	newVote, err := repo.ToggleVote(ctx, comment.ID.Hex(), userID, 1)
	if err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}
	if newVote != 1 {
		t.Errorf("expected vote value 1, got %d", newVote)
	}

	// Verify comment votes updated
	updated, err := repo.GetByID(ctx, comment.ID.Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if updated.Votes != 1 {
		t.Errorf("expected comment votes 1, got %d", updated.Votes)
	}

	// Toggle same vote (should remove)
	newVote, err = repo.ToggleVote(ctx, comment.ID.Hex(), userID, 1)
	if err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}
	if newVote != 0 {
		t.Errorf("expected vote value 0 after toggle, got %d", newVote)
	}

	updated, err = repo.GetByID(ctx, comment.ID.Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if updated.Votes != 0 {
		t.Errorf("expected comment votes 0 after toggle, got %d", updated.Votes)
	}

	// Test change from upvote to downvote
	if _, err := repo.ToggleVote(ctx, comment.ID.Hex(), userID, 1); err != nil {
		t.Fatalf("ToggleVote upvote failed: %v", err)
	}
	newVote, err = repo.ToggleVote(ctx, comment.ID.Hex(), userID, -1)
	if err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}
	if newVote != -1 {
		t.Errorf("expected vote value -1, got %d", newVote)
	}

	updated, err = repo.GetByID(ctx, comment.ID.Hex())
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if updated.Votes != -1 {
		t.Errorf("expected comment votes -1, got %d", updated.Votes)
	}
}

func TestCampaignCommentRepository_GetUserVote(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	comment := &models.CampaignComment{
		CampaignID: bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "testuser",
		Body:       "Comment for GetUserVote",
	}

	if err := repo.Create(ctx, comment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	userID := bson.NewObjectID().Hex()

	// No vote yet
	vote, err := campaignVote(repo, ctx, comment.ID.Hex(), userID)
	if err != nil {
		t.Fatalf("GetUserVote failed: %v", err)
	}
	if vote != 0 {
		t.Errorf("expected vote 0 for no vote, got %d", vote)
	}

	// Add vote
	if _, err := repo.ToggleVote(ctx, comment.ID.Hex(), userID, 1); err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}

	vote, err = campaignVote(repo, ctx, comment.ID.Hex(), userID)
	if err != nil {
		t.Fatalf("GetUserVote failed: %v", err)
	}
	if vote != 1 {
		t.Errorf("expected vote 1, got %d", vote)
	}
}

func TestCampaignCommentRepository_GetBatchUserVotes(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	campaignID := bson.NewObjectID()
	authorID := bson.NewObjectID()
	userID := bson.NewObjectID().Hex()

	// Create multiple comments
	var commentIDs []string
	for i := 0; i < 3; i++ {
		comment := &models.CampaignComment{
			CampaignID: campaignID,
			AuthorID:   authorID,
			AuthorName: "testuser",
			Body:       "Comment " + string(rune('A'+i)),
		}
		if err := repo.Create(ctx, comment); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		commentIDs = append(commentIDs, comment.ID.Hex())
	}

	// Vote on first and third comments
	if _, err := repo.ToggleVote(ctx, commentIDs[0], userID, 1); err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}
	if _, err := repo.ToggleVote(ctx, commentIDs[2], userID, -1); err != nil {
		t.Fatalf("ToggleVote failed: %v", err)
	}

	// Get batch votes
	votes, err := repo.GetBatchUserVotes(ctx, commentIDs, userID)
	if err != nil {
		t.Fatalf("GetBatchUserVotes failed: %v", err)
	}

	if votes[commentIDs[0]] != 1 {
		t.Errorf("expected vote 1 for comment 0, got %d", votes[commentIDs[0]])
	}
	if votes[commentIDs[1]] != 0 {
		t.Errorf("expected vote 0 for comment 1, got %d", votes[commentIDs[1]])
	}
	if votes[commentIDs[2]] != -1 {
		t.Errorf("expected vote -1 for comment 2, got %d", votes[commentIDs[2]])
	}
}

func TestCampaignCommentRepository_CountByCampaign(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	campaignID := bson.NewObjectID()
	authorID := bson.NewObjectID()

	// Create comments
	for i := 0; i < 5; i++ {
		comment := &models.CampaignComment{
			CampaignID: campaignID,
			AuthorID:   authorID,
			AuthorName: "testuser",
			Body:       "Comment " + string(rune('A'+i)),
		}
		if err := repo.Create(ctx, comment); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
	}

	count, err := repo.CountByCampaign(ctx, campaignID.Hex())
	if err != nil {
		t.Fatalf("CountByCampaign failed: %v", err)
	}

	if count != 5 {
		t.Errorf("expected count 5, got %d", count)
	}
}

func TestCampaignCommentRepository_DeleteRemovesVotes(t *testing.T) {
	db := getTestDB(t)

	repo := NewCampaignCommentRepository(db)
	ctx := context.Background()

	comment := &models.CampaignComment{
		CampaignID: bson.NewObjectID(),
		AuthorID:   bson.NewObjectID(),
		AuthorName: "testuser",
		Body:       "Comment with votes",
	}

	if err := repo.Create(ctx, comment); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Add some votes
	user1 := bson.NewObjectID().Hex()
	user2 := bson.NewObjectID().Hex()
	if _, err := repo.ToggleVote(ctx, comment.ID.Hex(), user1, 1); err != nil {
		t.Fatalf("ToggleVote user1 failed: %v", err)
	}
	if _, err := repo.ToggleVote(ctx, comment.ID.Hex(), user2, -1); err != nil {
		t.Fatalf("ToggleVote user2 failed: %v", err)
	}

	// Delete the comment
	if err := repo.Delete(ctx, comment.ID.Hex()); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	// Verify votes are also deleted
	vote1, err := campaignVote(repo, ctx, comment.ID.Hex(), user1)
	if err != nil {
		t.Fatalf("GetUserVote user1 failed: %v", err)
	}
	vote2, err := campaignVote(repo, ctx, comment.ID.Hex(), user2)
	if err != nil {
		t.Fatalf("GetUserVote user2 failed: %v", err)
	}

	if vote1 != 0 || vote2 != 0 {
		t.Errorf("expected votes to be removed after comment deletion")
	}
}

func campaignVote(repo *CampaignCommentRepository, ctx context.Context, commentID, userID string) (int, error) {
	votes, err := repo.GetBatchUserVotes(ctx, []string{commentID}, userID)
	return votes[commentID], err
}
