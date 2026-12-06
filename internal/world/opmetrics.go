package world

import (
	"errors"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// timeOp starts timing op for foreman_operation_duration_seconds (SPEC
// 24.6). Defer the call it returns with the address of the operation's
// named error result: defer timeOp(telemetry.OpImport)(&err).
func timeOp(op telemetry.Op) func(*error) {
	done := telemetry.TimeOperation(op, opRefused)
	return func(err *error) { done(*err) }
}

// opRefusals are the errors of a check that said no before the work began,
// or of a rule the input broke, as opposed to the work itself failing.
var opRefusals = []error{
	ErrBusy, ErrNoSpace, ErrNotDeleted, ErrWorldArchived,
	ErrBadGameVersion, ErrSpaceAgeOld, ErrNoSaves, ErrNoFolder, ErrSaveClash,
	ErrNameEmpty, ErrNameBad, ErrNameTaken, ErrSaveName, ErrWrongName,
	ErrWorldFileBad, ErrWorldFileNewer, ErrNotZip, ErrUnsafeEntry, ErrTooManyEntries,
	ErrUnsupportedFile,
}

func opRefused(err error) bool {
	for _, r := range opRefusals {
		if errors.Is(err, r) {
			return true
		}
	}
	return false
}
