package web

import (
	"net/http"
	"strconv"
	"time"
)

// retryAfter sets Retry-After to the whole seconds of wait, plus one, so a
// client that waits as told is never refused again for coming back early
// (SPEC 12.4, 14.19).
func retryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
}
