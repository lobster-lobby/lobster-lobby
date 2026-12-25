package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// DefaultRetentionSeconds is the 60-day TTL window (60 * 24 * 60 * 60) for operational collections.
const DefaultRetentionSeconds int32 = 5184000

// TTLTarget defines a collection and timestamp field governed by a TTL retention index.
type TTLTarget struct {
	Collection         string
	Field              string
	IndexName          string
	ExpireAfterSeconds int32
}

// RetentionTargets lists the collections that automatically expire documents after 60 days.
var RetentionTargets = []TTLTarget{
	{
		Collection:         "campaign_activities",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "campaign_events",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "reputation_events",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "asset_votes",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "campaign_comment_votes",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "debate_votes",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
	{
		Collection:         "poll_votes",
		Field:              "createdAt",
		IndexName:          "ttl_createdAt_60d",
		ExpireAfterSeconds: DefaultRetentionSeconds,
	},
}

// All returns all versioned migrations registered for the application.
func All() []Migration {
	return []Migration{
		{
			Version:     "001_ttl_retention_indexes",
			Description: "Create 60-day TTL retention indexes for activity, events, votes, and reputation history",
			Up:          applyTTLRetentionIndexes,
		},
	}
}

func applyTTLRetentionIndexes(ctx context.Context, db *mongo.Database) error {
	for _, target := range RetentionTargets {
		model := mongo.IndexModel{
			Keys: bson.D{{Key: target.Field, Value: 1}},
			Options: options.Index().
				SetName(target.IndexName).
				SetExpireAfterSeconds(target.ExpireAfterSeconds),
		}
		if _, err := db.Collection(target.Collection).Indexes().CreateOne(ctx, model); err != nil {
			return fmt.Errorf("create TTL index on %s.%s: %w", target.Collection, target.Field, err)
		}
	}
	return nil
}
