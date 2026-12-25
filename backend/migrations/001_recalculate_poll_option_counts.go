package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const recalculatePollOptionCountsVersion = "001_recalculate_poll_option_counts"

type pollMigrationDoc struct {
	ID      bson.ObjectID         `bson:"_id"`
	Options []pollOptionMigration `bson:"options"`
}

type pollOptionMigration struct {
	ID bson.ObjectID `bson:"_id"`
}

type pollVoteMigrationDoc struct {
	OptionIDs []bson.ObjectID `bson:"optionIds"`
}

func recalculatePollOptionCountsMigration() Migration {
	return Migration{
		Version:     recalculatePollOptionCountsVersion,
		Description: "Recalculate poll option vote counts and totalVotes from poll_votes",
		Up:          recalculatePollOptionCounts,
	}
}

// recalculatePollOptionCounts assumes single-process startup: the service stops
// the previous instance and runs migrations before listening for HTTP traffic,
// so no concurrent votes arrive between reading poll_votes and writing polls.
func recalculatePollOptionCounts(ctx context.Context, db *mongo.Database) (err error) {
	pollsColl := db.Collection("polls")
	votesColl := db.Collection("poll_votes")

	cursor, err := pollsColl.Find(ctx, bson.M{})
	if err != nil {
		return fmt.Errorf("find polls: %w", err)
	}
	defer func() {
		if closeErr := cursor.Close(ctx); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	var polls []pollMigrationDoc
	if err := cursor.All(ctx, &polls); err != nil {
		return fmt.Errorf("decode polls: %w", err)
	}

	for _, poll := range polls {
		optionCounts, totalVotes, err := countVotesForPoll(ctx, votesColl, poll.ID)
		if err != nil {
			return fmt.Errorf("count votes for poll %s: %w", poll.ID.Hex(), err)
		}

		setFields := bson.M{"totalVotes": totalVotes}
		for idx, opt := range poll.Options {
			setFields[fmt.Sprintf("options.%d.votes", idx)] = optionCounts[opt.ID]
		}

		if _, err := pollsColl.UpdateOne(
			ctx,
			bson.M{"_id": poll.ID},
			bson.M{"$set": setFields},
		); err != nil {
			return fmt.Errorf("update counts for poll %s: %w", poll.ID.Hex(), err)
		}
	}

	return nil
}

func countVotesForPoll(ctx context.Context, votesColl *mongo.Collection, pollID bson.ObjectID) (counts map[bson.ObjectID]int, total int, err error) {
	cursor, err := votesColl.Find(ctx, bson.M{"pollId": pollID})
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if closeErr := cursor.Close(ctx); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	var votes []pollVoteMigrationDoc
	if err := cursor.All(ctx, &votes); err != nil {
		return nil, 0, err
	}

	counts = make(map[bson.ObjectID]int)
	for _, vote := range votes {
		total++
		for _, optID := range vote.OptionIDs {
			counts[optID]++
		}
	}
	return counts, total, nil
}
