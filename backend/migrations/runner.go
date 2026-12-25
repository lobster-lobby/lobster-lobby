package migrations

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"
)

const SchemaMigrationsCollection = "schema_migrations"

// All returns all versioned migrations registered for the application.
func All() []Migration {
	return []Migration{
		recalculatePollOptionCountsMigration(),
	}
}

// Migration defines a single versioned, idempotent database migration step.
type Migration struct {
	Version     string
	Description string
	Up          func(ctx context.Context, db *mongo.Database) error
}

// Record represents an applied migration stored in the schema_migrations collection.
type Record struct {
	Version     string    `bson:"version"`
	Description string    `bson:"description"`
	AppliedAt   time.Time `bson:"appliedAt"`
}

// Store abstracts persistence of applied migration versions for testability.
type Store interface {
	EnsureSchema(ctx context.Context) error
	AppliedVersions(ctx context.Context) (map[string]bool, error)
	MarkApplied(ctx context.Context, version, description string, appliedAt time.Time) error
}

// MongoStore persists applied migrations in the schema_migrations MongoDB collection.
type MongoStore struct {
	coll *mongo.Collection
}

// NewMongoStore returns a Store backed by the schema_migrations collection.
func NewMongoStore(db *mongo.Database) *MongoStore {
	return &MongoStore{coll: db.Collection(SchemaMigrationsCollection)}
}

func (s *MongoStore) EnsureSchema(ctx context.Context) error {
	_, err := s.coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "version", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_migration_version"),
	})
	return err
}

func (s *MongoStore) AppliedVersions(ctx context.Context) (applied map[string]bool, err error) {
	cursor, err := s.coll.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := cursor.Close(ctx); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	var records []Record
	if err := cursor.All(ctx, &records); err != nil {
		return nil, err
	}

	applied = make(map[string]bool, len(records))
	for _, rec := range records {
		applied[rec.Version] = true
	}
	return applied, nil
}

func (s *MongoStore) MarkApplied(ctx context.Context, version, description string, appliedAt time.Time) error {
	_, err := s.coll.UpdateOne(
		ctx,
		bson.M{"version": version},
		bson.M{
			"$setOnInsert": Record{
				Version:     version,
				Description: description,
				AppliedAt:   appliedAt.UTC(),
			},
		},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// Runner applies pending migrations in ascending version order.
type Runner struct {
	db         *mongo.Database
	store      Store
	migrations []Migration
	logger     *zap.Logger
	now        func() time.Time
}

// NewRunner constructs a Runner backed by MongoDB's schema_migrations collection.
func NewRunner(db *mongo.Database, migrations []Migration, logger *zap.Logger) *Runner {
	return NewRunnerWithStore(db, NewMongoStore(db), migrations, logger)
}

// NewRunnerWithStore constructs a Runner with a custom Store implementation.
func NewRunnerWithStore(db *mongo.Database, store Store, migrations []Migration, logger *zap.Logger) *Runner {
	if logger == nil {
		logger = zap.NewNop()
	}
	copied := make([]Migration, len(migrations))
	copy(copied, migrations)
	return &Runner{
		db:         db,
		store:      store,
		migrations: copied,
		logger:     logger,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// Run validates, sorts, and executes all unapplied migrations, returning the versions applied.
func (r *Runner) Run(ctx context.Context) ([]string, error) {
	if r.store == nil {
		return nil, errors.New("migration store must not be nil")
	}
	if err := validateMigrations(r.migrations); err != nil {
		return nil, err
	}

	sorted := make([]Migration, len(r.migrations))
	copy(sorted, r.migrations)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Version < sorted[j].Version
	})

	if err := r.store.EnsureSchema(ctx); err != nil {
		return nil, fmt.Errorf("ensure migration schema: %w", err)
	}

	applied, err := r.store.AppliedVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("load applied migrations: %w", err)
	}

	var ran []string
	for _, m := range sorted {
		if applied[m.Version] {
			continue
		}
		r.logger.Info("applying migration",
			zap.String("version", m.Version),
			zap.String("description", m.Description),
		)
		if err := m.Up(ctx, r.db); err != nil {
			return ran, fmt.Errorf("migration %s failed: %w", m.Version, err)
		}
		if err := r.store.MarkApplied(ctx, m.Version, m.Description, r.now()); err != nil {
			return ran, fmt.Errorf("record migration %s: %w", m.Version, err)
		}
		ran = append(ran, m.Version)
	}
	return ran, nil
}

func validateMigrations(list []Migration) error {
	seen := make(map[string]bool, len(list))
	for _, m := range list {
		if m.Version == "" {
			return errors.New("migration version must not be empty")
		}
		if m.Up == nil {
			return fmt.Errorf("migration %s has nil Up function", m.Version)
		}
		if seen[m.Version] {
			return fmt.Errorf("duplicate migration version %q", m.Version)
		}
		seen[m.Version] = true
	}
	return nil
}
