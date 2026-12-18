package bootstrap

import (
	"context"
	"log/slog"

	"example.com/greeter/internal/platform/auth"
	"example.com/greeter/internal/platform/config"
)

// roles is the reviewed role table used when PERMISSIONS=roles: each role and
// the permissions it grants, such as payments.submit-transfer; "*" grants
// every permission. Review it before enabling roles beyond a developer machine.
var roles = auth.RoleTable{
	"admin": {"*"},
}

// Wire is the explicit composition root. Initialize adapters here and pass each
// operation only the capabilities its own dependency struct requires. No globals,
// runtime service locator, reflection container, or implicit module discovery.
func Wire(ctx context.Context, cfg config.Config, logger *slog.Logger) (Dependencies, func(), error) {
	if err := ctx.Err(); err != nil {
		return Dependencies{}, nil, err
	}
	access, err := NewAccess(cfg, roles, nil)
	if err != nil {
		return Dependencies{}, nil, err
	}
	deps := Dependencies{Access: access, Logger: logger}
	return deps, func() {}, nil
}
