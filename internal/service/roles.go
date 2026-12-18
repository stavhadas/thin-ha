package service

import (
	"context"

	"github.com/stavhadas/thin-ha/internal/auth"
)

// Role is a user role (FR-61).
type Role = auth.Role

// Roles.
const (
	RoleAdmin = auth.RoleAdmin
	RoleUser  = auth.RoleUser
)

// Principal is who a call acts for: a user, through a session or a token.
type Principal = auth.Principal

type principalKey struct{}

// WithPrincipal returns ctx acting for p. Commands sent with it carry the
// user as their source.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	if p.UserID != "" {
		ctx = WithSource(ctx, Source{Kind: "user", ID: p.UserID})
	}
	return context.WithValue(ctx, principalKey{}, p)
}

// WithSystem returns ctx acting for the hub itself, which may do
// everything: startup and the automation engine use it, never a request.
func WithSystem(ctx context.Context) context.Context {
	return context.WithValue(ctx, principalKey{}, Principal{Role: RoleAdmin})
}

// PrincipalOf returns who ctx acts for. Without one it has no role, so a
// caller that forgot to say who it is can't make admin changes.
func PrincipalOf(ctx context.Context) Principal {
	p, _ := ctx.Value(principalKey{}).(Principal)
	return p
}

func requireAdmin(ctx context.Context) error {
	if PrincipalOf(ctx).Role != RoleAdmin {
		return errorf(CodeForbidden, "this needs the admin role")
	}
	return nil
}
