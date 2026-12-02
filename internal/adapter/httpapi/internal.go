package httpapi

import (
	"context"
	"expvar"
	"net/http"
	"time"
)

// ReadinessCheck returns nil when a dependency is ready.
type ReadinessCheck func(ctx context.Context) error

// InternalHandler serves /livez, /readyz and /debug/vars on the internal port (ADR 0010).
func InternalHandler(version string, checks map[string]ReadinessCheck) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		failed := map[string]string{}
		for name, check := range checks {
			if err := check(ctx); err != nil {
				failed[name] = err.Error()
			}
		}
		if len(failed) > 0 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not ready", "failed": failed})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.Handle("GET /debug/vars", expvar.Handler())
	return mux
}
