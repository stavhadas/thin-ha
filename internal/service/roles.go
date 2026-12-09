package service

import "context"

// Role is a user role (FR-61).
type Role string

// Roles.
const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

type roleKey struct{}

// WithRole returns ctx carrying the caller's role.
func WithRole(ctx context.Context, r Role) context.Context {
	return context.WithValue(ctx, roleKey{}, r)
}

// RoleOf returns the caller's role. Until users arrive in M4 every caller
// is the placeholder admin (decision 0006).
func RoleOf(ctx context.Context) Role {
	if r, ok := ctx.Value(roleKey{}).(Role); ok {
		return r
	}
	return RoleAdmin
}

func requireAdmin(ctx context.Context) error {
	if RoleOf(ctx) != RoleAdmin {
		return errorf(CodeForbidden, "this needs the admin role")
	}
	return nil
}
