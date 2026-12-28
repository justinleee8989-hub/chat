package chat

import (
	"context"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
)

// imSessions ends a user's OpenIM sessions with the OpenIM admin token, so it works where the
// request has no user token (a password reset).
type imSessions struct {
	api imapi.CallerInterface
}

// signOut ends every OpenIM session of the user, on all platforms.
func (s imSessions) signOut(ctx context.Context, userID string) error {
	token, err := s.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	return s.api.ForceOffLine(mctx.WithApiToken(ctx, token), userID)
}
