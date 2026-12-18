// Package auth decides who the caller is and what each operation allows (EDGE).
// Every endpoint names a permission, and the zero Access refuses every request:
// a service answers only after bootstrap.Wire chooses how callers prove who they
// are and which permissions their roles hold. Any doubt is a refusal.
package auth

import (
	"context"
	"errors"
	"strings"

	"gsvc.local/cli/internal/assets/runtime/fault"
)

// Permission names one operation's right, such as payments.submit-transfer.
type Permission string

// Principal is a verified caller: a person or a service.
type Principal struct {
	Subject string
	Roles   []string
}

// ErrUnauthenticated means the caller's credentials are missing or not valid.
var ErrUnauthenticated = errors.New("caller is not authenticated")

// Authenticator verifies the caller from the request's Authorization header.
// It returns ErrUnauthenticated for missing or bad credentials and a
// fault.Unavailable error when it cannot reach what verifies them.
type Authenticator interface {
	Authenticate(ctx context.Context, authorization string) (Principal, error)
}

// Authorizer decides whether a verified caller holds a permission.
type Authorizer interface {
	Allowed(ctx context.Context, caller Principal, permission Permission) (bool, error)
}

// Access is the pair every protected endpoint checks. Its zero value denies.
type Access struct {
	Authenticator Authenticator
	Authorizer    Authorizer
}

// Configured reports whether both parts are wired.
func (a Access) Configured() bool { return a.Authenticator != nil && a.Authorizer != nil }

// Check authenticates the caller, then authorizes the permission: 503 while
// access is not wired, 401 for bad credentials, 403 for a missing permission.
// A refused but verified caller is still returned, so the refusal is logged
// with who asked.
func (a Access) Check(ctx context.Context, authorization string, permission Permission) (Principal, error) {
	if !a.Configured() {
		return Principal{}, fault.New(fault.Unavailable, "access control is not configured")
	}
	caller, err := a.Authenticator.Authenticate(ctx, authorization)
	if errors.Is(err, ErrUnauthenticated) || (err == nil && strings.TrimSpace(caller.Subject) == "") {
		return Principal{}, fault.New(fault.Unauthenticated, "authentication required")
	}
	if err != nil {
		return Principal{}, err
	}
	allowed, err := a.Authorizer.Allowed(ctx, caller, permission)
	if err != nil {
		return caller, err
	}
	if !allowed {
		return caller, fault.New(fault.Forbidden, "permission denied")
	}
	return caller, nil
}

// Local treats every request as one developer. Configuration accepts it only
// with APP_ENV=development on a loopback HTTP_ADDR.
type Local struct{ Caller Principal }

func (l Local) Authenticate(context.Context, string) (Principal, error) { return l.Caller, nil }

// DenyAll grants nothing. It is the authorizer while PERMISSIONS=deny.
type DenyAll struct{}

func (DenyAll) Allowed(context.Context, Principal, Permission) (bool, error) { return false, nil }

// RoleTable grants a permission when one of the caller's roles lists it, or
// lists "*". Keep the table in reviewed code, never in a request.
type RoleTable map[string][]Permission

func (t RoleTable) Allowed(_ context.Context, caller Principal, permission Permission) (bool, error) {
	for _, role := range caller.Roles {
		for _, granted := range t[role] {
			if granted == permission || granted == "*" {
				return true, nil
			}
		}
	}
	return false, nil
}

type principalKey struct{}

// WithPrincipal carries the verified caller into the operation.
func WithPrincipal(ctx context.Context, caller Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, caller)
}

// PrincipalFrom is the verified caller of this request, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	caller, ok := ctx.Value(principalKey{}).(Principal)
	return caller, ok
}
