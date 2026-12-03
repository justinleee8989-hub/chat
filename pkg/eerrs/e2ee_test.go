package eerrs

import (
	"errors"
	"testing"

	"github.com/openimsdk/tools/errs"
)

type sensitiveE2EEError struct{ formatted *bool }

func (e sensitiveE2EEError) Error() string {
	*e.formatted = true
	return "sensitive-database-material-fixture"
}

func TestE2EEErrorBoundaryPreservesCodesWithoutFormattingMaterials(t *testing.T) {
	formatted := false
	for _, tc := range []struct {
		name  string
		input error
		code  int
	}{
		{"raw database", sensitiveE2EEError{&formatted}, errs.ServerInternalError},
		{"wrapped database", errs.WrapMsg(sensitiveE2EEError{&formatted}, "sensitive-wrapper"), errs.ServerInternalError},
		{"argument", errs.ErrArgs.WrapMsg("sensitive-input"), errs.ArgsError},
		{"group key conflict", ErrGroupKeyConflict.WithDetail("sensitive-version-detail"), ErrGroupKeyConflict.Code()},
		{"revoked", ErrDeviceRevoked.WrapMsg("sensitive-device-material"), ErrDeviceRevoked.Code()},
		{"arbitrary message", errs.NewCodeError(ErrKeyVersionStale.Code(), "sensitive-message").WithDetail("sensitive-share"), ErrKeyVersionStale.Code()},
		{"invalid code", errs.NewCodeError(-1, "sensitive-message"), errs.ServerInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual := RedactE2EEError(tc.input)
			var coded errs.CodeError
			if !errors.As(actual, &coded) || coded.Code() != tc.code || coded.Msg() != "E2EE request failed" || coded.Detail() != "" {
				t.Fatal("numeric error contract or redaction changed")
			}
			if errors.Unwrap(actual) != nil || formatted {
				t.Fatal("original error was retained or formatted")
			}
			again := RedactE2EEError(actual)
			if again.Error() != actual.Error() {
				t.Fatal("redaction is not idempotent")
			}
		})
	}
	if RedactE2EEError(nil) != nil {
		t.Fatal("successful response became an error")
	}
}
