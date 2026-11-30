package web

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 14.5, 14.6: the world layer's save zip refusals reach the page in the
// same words the upload check used, so any way in shows them alike.
func TestSaveZipRefusalWords(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want i18n.Msg
	}{
		{world.ErrNotZip, i18n.M("worlds.upload.not_zip")},
		{world.ErrUnsafeEntry, i18n.M("worlds.upload.unsafe_entry")},
		{world.ErrTooManyEntries, i18n.M("worlds.upload.too_many_entries")},
		{fmt.Errorf("add: %w", world.UnpackLimitError{Limit: 5 << 20}), i18n.M("worlds.upload.unpack_limit", "limit", i18n.Size(5<<20))},
	} {
		status, msg := worldError(tc.err)
		got, want := i18n.English.Format(msg), i18n.English.Format(tc.want)
		if status != http.StatusUnprocessableEntity || got != want {
			t.Errorf("%v: %d %q, want 422 %q", tc.err, status, got, want)
		}
	}
}
