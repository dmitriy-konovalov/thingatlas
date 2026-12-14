package mid

import (
	"fmt"
	"net/http"

	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// Recoverer turns a handler panic into one structured event and a JSON 500
// response. It replaces chi's Recoverer, which prints the panic value and a
// goroutine dump outside the structured log stream. The panic value itself is
// not logged: it can carry request data, so only its type is recorded.
func Recoverer(l zerolog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}

				event := l.Error().
					Str("event", oplog.EventHTTPPanic).
					Str("panic_type", fmt.Sprintf("%T", recovered))
				oplog.Attach(event, r.Context()).Msg("panic recovered")

				if sw, ok := w.(interface{ Status() int }); ok && sw.Status() != 0 {
					return
				}
				_ = server.JSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Unknown Error"})
			}()

			next.ServeHTTP(w, r)
		})
	}
}
