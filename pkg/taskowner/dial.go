package taskowner

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/svcauth"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Dial returns the Checker of a service configured with Project Service's
// ProjectPlatformAdminService address, authenticating as that service. Without
// an address it returns nil, and every task_id is refused.
func Dial(ctx context.Context, addr, tokenURL, clientID, clientSecret, audience string) (Checker, error) {
	if addr == "" {
		return nil, nil
	}
	client, err := svcauth.DialClient(ctx, addr, tokenURL, clientID, clientSecret, audience, projectv1.NewProjectPlatformAdminServiceClient)
	if err != nil {
		return nil, fmt.Errorf("taskowner: dial project platform admin: %w", err)
	}
	return NewChecker(client), nil
}
