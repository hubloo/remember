package api

import (
	"net/http"
	"time"

	"github.com/rs/zerolog"
)

// logged returns next, which logs each request of the listener named listener once answered: its
// method, the pattern of its route, its status and how long it took. Never its path, its query nor
// its body, which may hold what a session holds. A success is logged at debug, since the hooks of
// every session call the server at each of their moments; a refusal at info; a failure, whose
// cause the route logs, at warn.
func logged(listener string, next http.Handler, log zerolog.Logger) http.Handler {
	log = log.With().Str("listener", listener).Logger()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		event := log.Debug()
		switch {
		case status >= http.StatusInternalServerError:
			event = log.Warn()
		case status >= http.StatusBadRequest:
			event = log.Info()
		}
		// The mux of the listener sets the pattern on r as it routes it: the pattern of the route
		// that served it, or / for none.
		event.Str("method", r.Method).Str("route", r.Pattern).Int("status", status).
			Dur("duration", time.Since(start)).Msg("answer a request")
	})
}

// statusRecorder keeps the status a handler writes.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	// An informational status comes before the status of the answer.
	if s.status == 0 && status >= http.StatusOK {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(p) //nolint:wrapcheck // a writer passes the errors of its writer
}

// Unwrap gives http.ResponseController the writer of the connection.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}
