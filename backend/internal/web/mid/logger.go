package mid

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"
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

func (s *spy) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	return hj.Hijack()
}

func Logger(l zerolog.Logger) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqID, _ := r.Context().Value(middleware.RequestIDKey).(string)

			path := redactInvitationPath(r.URL.Path)
			l.Info().Ctx(r.Context()).Str("method", r.Method).Str("path", path).Str("rid", reqID).Msg("request received")

			s := &spy{ResponseWriter: w}
			h.ServeHTTP(s, r)

			l.Info().Ctx(r.Context()).Str("method", r.Method).Str("path", path).Int("status", s.status).Str("rid", reqID).Msg("request finished")
		})
	}
}

// redactInvitationPath removes a raw member-invitation credential from the
// logged path. Invitation tokens are 26-character base32 strings; collection
// and invitation IDs in the same routes are UUIDs. The credential must not be
// recoverable from request logs.
func redactInvitationPath(path string) string {
	const prefix = "/api/v1/groups/invitations/"
	if !strings.HasPrefix(path, prefix) {
		return path
	}
	rest := strings.TrimPrefix(path, prefix)
	segment, tail, _ := strings.Cut(rest, "/")
	if len(segment) != 26 || segment == "continue" || segment == "resume" {
		return path
	}
	if tail == "" {
		return prefix + "[invitation-redacted]"
	}
	return prefix + "[invitation-redacted]/" + tail
}
