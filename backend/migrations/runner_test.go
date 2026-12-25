package migrations

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
)

type memoryStore struct {
	schemaEnsured bool
	applied       map[string]Record
	ensureErr     error
	markErr       error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{applied: make(map[string]Record)}
}

func (m *memoryStore) EnsureSchema(_ context.Context) error {
	if m.ensureErr != nil {
		return m.ensureErr
	}
	m.schemaEnsured = true
	return nil
}

func (m *memoryStore) AppliedVersions(_ context.Context) (map[string]bool, error) {
	out := make(map[string]bool, len(m.applied))
	for k := range m.applied {
		out[k] = true
	}
	return out, nil
}

func (m *memoryStore) MarkApplied(_ context.Context, version, description string, appliedAt time.Time) error {
	if m.markErr != nil {
		return m.markErr
	}
	m.applied[version] = Record{
		Version:     version,
		Description: description,
		AppliedAt:   appliedAt,
	}
	return nil
}

func TestRunnerAppliesPendingInOrderAndIsIdempotent(t *testing.T) {
	store := newMemoryStore()
	var executed []string

	list := []Migration{
		{
			Version:     "002_second",
			Description: "second step",
			Up: func(_ context.Context, _ *mongo.Database) error {
				executed = append(executed, "002_second")
				return nil
			},
		},
		{
			Version:     "001_first",
			Description: "first step",
			Up: func(_ context.Context, _ *mongo.Database) error {
				executed = append(executed, "001_first")
				return nil
			},
		},
	}

	runner := NewRunnerWithStore(nil, store, list, zap.NewNop())

	ran, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("first run failed: %v", err)
	}
	want := []string{"001_first", "002_second"}
	if !reflect.DeepEqual(ran, want) || !reflect.DeepEqual(executed, want) {
		t.Fatalf("expected order %v, got ran=%v executed=%v", want, ran, executed)
	}
	if !store.schemaEnsured {
		t.Fatal("expected EnsureSchema to be called")
	}

	// Second run should skip all already-applied migrations.
	ranAgain, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	if len(ranAgain) != 0 {
		t.Fatalf("expected 0 migrations on second run, got %v", ranAgain)
	}
	if len(executed) != 2 {
		t.Fatalf("expected migrations not to re-execute, got %v", executed)
	}
}

func TestRunnerStopsOnErrorWithoutMarkingFailedMigration(t *testing.T) {
	store := newMemoryStore()
	boom := errors.New("index creation failed")
	thirdRan := false

	list := []Migration{
		{
			Version:     "001_ok",
			Description: "succeeds",
			Up:          func(_ context.Context, _ *mongo.Database) error { return nil },
		},
		{
			Version:     "002_fail",
			Description: "fails",
			Up:          func(_ context.Context, _ *mongo.Database) error { return boom },
		},
		{
			Version:     "003_after",
			Description: "should not run",
			Up: func(_ context.Context, _ *mongo.Database) error {
				thirdRan = true
				return nil
			},
		},
	}

	runner := NewRunnerWithStore(nil, store, list, zap.NewNop())
	ran, err := runner.Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("expected boom error, got %v", err)
	}
	if !reflect.DeepEqual(ran, []string{"001_ok"}) {
		t.Fatalf("expected only 001_ok to be recorded, got %v", ran)
	}
	if _, ok := store.applied["002_fail"]; ok {
		t.Fatal("failed migration must not be marked applied")
	}
	if thirdRan {
		t.Fatal("subsequent migration must not run after failure")
	}
}

func TestRunnerRejectsInvalidDefinitions(t *testing.T) {
	store := newMemoryStore()

	cases := []struct {
		name string
		list []Migration
	}{
		{
			name: "empty version",
			list: []Migration{{Version: "", Up: func(context.Context, *mongo.Database) error { return nil }}},
		},
		{
			name: "nil up func",
			list: []Migration{{Version: "001", Up: nil}},
		},
		{
			name: "duplicate version",
			list: []Migration{
				{Version: "001", Up: func(context.Context, *mongo.Database) error { return nil }},
				{Version: "001", Up: func(context.Context, *mongo.Database) error { return nil }},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := NewRunnerWithStore(nil, store, tc.list, zap.NewNop())
			if _, err := runner.Run(context.Background()); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestRetentionTargetsUseSixtyDayTTL(t *testing.T) {
	const sixtyDays int32 = 60 * 24 * 60 * 60
	if DefaultRetentionSeconds != sixtyDays {
		t.Fatalf("expected DefaultRetentionSeconds=%d, got %d", sixtyDays, DefaultRetentionSeconds)
	}

	found := make(map[string]bool)
	for _, target := range RetentionTargets {
		if target.Field != "createdAt" {
			t.Errorf("expected createdAt field on %s, got %s", target.Collection, target.Field)
		}
		if target.ExpireAfterSeconds != sixtyDays {
			t.Errorf("expected 60-day TTL on %s, got %d", target.Collection, target.ExpireAfterSeconds)
		}
		found[target.Collection] = true
	}

	required := []string{
		"campaign_activities",
		"campaign_events",
		"reputation_events",
		"asset_votes",
		"campaign_comment_votes",
		"debate_votes",
		"poll_votes",
	}
	for _, coll := range required {
		if !found[coll] {
			t.Errorf("expected TTL target for collection %q", coll)
		}
	}

	all := All()
	if len(all) == 0 || all[0].Version != "001_ttl_retention_indexes" {
		t.Fatalf("expected 001_ttl_retention_indexes in All(), got %+v", all)
	}
}
