package mid

import (
	"net/http"

	"github.com/rs/zerolog/log"
)

// FlushCollectionResponse sends buffered response data before the handler
// releases its journal fence. Use only for non-upgraded HTTP responses.
func FlushCollectionResponse(w http.ResponseWriter, serveErr error) error {
	if serveErr != nil {
		return serveErr
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		log.Debug().Err(err).Msg("could not flush protected collection response")
	}
	return nil
}
