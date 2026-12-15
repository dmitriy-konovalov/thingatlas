package mid

import (
	"net/http"

	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// FlushCollectionResponse sends buffered response data before the handler
// releases its journal fence. Use only for non-upgraded HTTP responses.
func FlushCollectionResponse(w http.ResponseWriter, serveErr error) error {
	if serveErr != nil {
		return serveErr
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		log.Debug().Str("event", oplog.EventHTTPError).Str("error_type", oplog.ErrorType(err)).Msg("could not flush protected collection response")
	}
	return nil
}
