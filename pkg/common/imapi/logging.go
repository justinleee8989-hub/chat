package imapi

import (
	"context"
	"time"

	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/log"
)

type redactedLogsKey struct{}

// WithRedactedLogs excludes request/response payloads and raw upstream errors.
// The marker is local to chat, inherited by bounded/background child contexts,
// and never changes the request sent to OpenIM.
func WithRedactedLogs(ctx context.Context) context.Context {
	return context.WithValue(ctx, redactedLogsKey{}, true)
}

func apiLogFields(ctx context.Context, api string, duration time.Duration, req, resp any, err error) ([]any, error) {
	fields := []any{"api", api, "duration", duration}
	redacted, _ := ctx.Value(redactedLogsKey{}).(bool)
	// Token endpoints always carry credentials, regardless of their caller.
	if redacted || api == "/auth/get_admin_token" || api == "/auth/get_user_token" {
		return fields, eerrs.RedactE2EEError(err)
	}
	return append(fields, "req", req, "resp", resp), err
}

func logAPICall(ctx context.Context, api string, start time.Time, req, resp any, err error) error {
	fields, safeErr := apiLogFields(ctx, api, time.Since(start), req, resp, err)
	if safeErr != nil {
		log.ZError(ctx, "api caller failed", safeErr, fields...)
	} else {
		log.ZInfo(ctx, "api caller success resp", fields...)
	}
	return safeErr
}
