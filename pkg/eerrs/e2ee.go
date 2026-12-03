package eerrs

import (
	"errors"
	"math"

	"github.com/openimsdk/tools/errs"
)

// RedactE2EEError keeps the numeric contract without formatting upstream errors.
// Database/transport errors and CodeError details may contain encrypted payloads
// or credentials. Callers must not attach the original error as a cause or field.
func RedactE2EEError(err error) error {
	if err == nil {
		return nil
	}
	code := errs.ServerInternalError
	var coded errs.CodeError
	if errors.As(err, &coded) {
		if value := coded.Code(); value > 0 && uint64(value) <= math.MaxUint32 {
			code = value
		}
	}
	return errs.NewCodeError(code, "E2EE request failed")
}
