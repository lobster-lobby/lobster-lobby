package handlers

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
)

// UserFinder abstracts user lookup by ID for handler testability.
type UserFinder interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*models.User, error)
}

// isModeratorOrAdmin reports whether the given user has moderator or admin privileges.
// Lookup errors fail closed (returns false).
func isModeratorOrAdmin(ctx context.Context, users UserFinder, userID bson.ObjectID) bool {
	if users == nil {
		return false
	}
	user, err := users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return false
	}
	return user.Role == "moderator" || user.Role == "admin"
}

// isAdminUser reports whether the given user has admin privileges.
// Lookup errors fail closed (returns false).
func isAdminUser(ctx context.Context, users UserFinder, userID bson.ObjectID) bool {
	if users == nil {
		return false
	}
	user, err := users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return false
	}
	return user.Role == "admin"
}
