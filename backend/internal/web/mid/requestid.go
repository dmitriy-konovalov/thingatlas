package mid

import (
	"net/http"
	"strings"

	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// RequestID assigns a server-generated correlation ID to every incoming
// request and returns it as X-Request-ID. An ordinary client cannot choose its
// own ID; only a trusted service hop may adopt the caller's value later, see
// AdoptServiceRequestID.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, holder := oplog.NewContext(r.Context())
		w.Header().Set(oplog.RequestIDHeader, holder.ID())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AdoptServiceRequestID lets an authenticated service-to-service call keep the
// caller's correlation ID. It must run only after the incoming service
// credential has been verified: proxy headers alone never grant trust.
// Invalid, repeated or malformed values are ignored and the server-assigned ID
// stays in force.
func AdoptServiceRequestID(w http.ResponseWriter, r *http.Request) *http.Request {
	values := r.Header.Values(oplog.RequestIDHeader)
	if len(values) != 1 {
		return r
	}
	id := values[0]
	if strings.Contains(id, ",") || !oplog.ValidRequestID(id) {
		return r
	}

	holder := oplog.FromContext(r.Context())
	if holder == nil || !holder.Adopt(id) {
		return r
	}
	w.Header().Set(oplog.RequestIDHeader, id)
	return r
}
