package repository

import (
	"regexp"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestBuildRepListFilter_EscapesRegexMetacharacters(t *testing.T) {
	tests := []struct {
		name           string
		search         string
		shouldMatch    string
		shouldNotMatch string
	}{
		{
			name:           "dot star wildcard",
			search:         ".*",
			shouldMatch:    "Rep .* Literal",
			shouldNotMatch: "Jane Doe",
		},
		{
			name:           "character class",
			search:         "[a-z]",
			shouldMatch:    "Senator [a-z]",
			shouldNotMatch: "alice",
		},
		{
			name:           "capturing group",
			search:         "(foo)",
			shouldMatch:    "Rep (foo) Bar",
			shouldNotMatch: "Rep foo Bar",
		},
		{
			name:           "quantifiers and anchors",
			search:         "^a+b?$",
			shouldMatch:    "Name ^a+b?$ End",
			shouldNotMatch: "aaab",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			filter := buildRepListFilter(RepListOpts{Search: tc.search})
			nameFilter, ok := filter["name"].(bson.M)
			if !ok {
				t.Fatalf("expected bson.M for name filter, got %T", filter["name"])
			}

			pattern, ok := nameFilter["$regex"].(string)
			if !ok {
				t.Fatalf("expected string $regex, got %T", nameFilter["$regex"])
			}
			expected := regexp.QuoteMeta(tc.search)
			if pattern != expected {
				t.Errorf("expected escaped regex %q, got %q", expected, pattern)
			}
			if nameFilter["$options"] != "i" {
				t.Errorf("expected case-insensitive $options \"i\", got %v", nameFilter["$options"])
			}

			re, err := regexp.Compile("(?i)" + pattern)
			if err != nil {
				t.Fatalf("compiled regex failed: %v", err)
			}
			if !re.MatchString(tc.shouldMatch) {
				t.Errorf("expected pattern %q to match literal %q", pattern, tc.shouldMatch)
			}
			if re.MatchString(tc.shouldNotMatch) {
				t.Errorf("expected pattern %q NOT to match %q as regex wildcard", pattern, tc.shouldNotMatch)
			}
		})
	}
}
