package reportshttp

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// logRoute names a request in a log line by its matched route pattern: the raw
// path holds ids.
func logRoute(r *http.Request) string {
	if rc := chi.RouteContext(r.Context()); rc != nil {
		if p := rc.RoutePattern(); p != "" {
			return p
		}
	}
	return "unmatched"
}
