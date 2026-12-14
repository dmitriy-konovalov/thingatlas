package mid

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

type spy struct {
	http.ResponseWriter
	status int
}

func (s *spy) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Write implicitly sends a 200 status if the handler hasn't called
// WriteHeader yet, matching how http.ResponseWriter behaves. Without this
// override, a handler that writes a body without an explicit WriteHeader
// call leaves s.status at its zero value.
func (s *spy) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}

	return s.ResponseWriter.Write(b)
}

// Unwrap exposes the wrapped writer to http.ResponseController, which walks
// the Unwrap chain to reach the underlying connection. Without it a handler
// cannot clear the server's write deadline, and long streaming downloads get
// truncated mid-body by Web.WriteTimeout.
func (s *spy) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// Status reports the status code written so far, or zero before the header.
func (s *spy) Status() int {
	return s.status
}

func (s *spy) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	return hj.Hijack()
}

// Logger emits exactly one final line per request with the method, the safe
// route template, the status and the duration. The handler's route pattern
// never contains URL values, so an invitation credential in a path is not
// copied into the log. A request that matched no route gets a fixed label.
func Logger(l zerolog.Logger) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			s := &spy{ResponseWriter: w}
			h.ServeHTTP(s, r)

			status := s.status
			if status == 0 {
				status = http.StatusOK
			}

			route := "unmatched"
			if rctx := chi.RouteContext(r.Context()); rctx != nil {
				if pattern := rctx.RoutePattern(); pattern != "" {
					route = pattern
				}
			}

			event := l.Info().
				Str("event", oplog.EventHTTPRequest).
				Str("method", r.Method).
				Str("route", route).
				Int("status", status).
				Int64("duration_ms", time.Since(start).Milliseconds())
			oplog.Attach(event, r.Context()).Msg("request finished")
		})
	}
}
