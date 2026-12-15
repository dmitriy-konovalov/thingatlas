package main

import (
	"context"
	"io"
	stdlog "log"
	"os"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// buildLogger returns the process logger for the configured format. JSON mode
// keeps the machine contract: one validated object per line on stderr with
// time, level, service and an allowlisted event. Text mode remains the
// human-readable default.
func buildLogger(format string, out io.Writer) zerolog.Logger {
	if format == config.LogFormatJSON {
		return zerolog.New(&oplog.SafeWriter{Out: out}).
			With().Timestamp().Logger()
	}
	return zerolog.New(out).Output(zerolog.ConsoleWriter{Out: out}).
		With().Timestamp().Caller().Logger()
}

// bootstrapLogger builds a logger before configuration parsing so startup
// failures still follow the configured format and the JSON contract.
func bootstrapLogger() zerolog.Logger {
	format := config.LogFormatText
	if os.Getenv("HBOX_LOG_FORMAT") == config.LogFormatJSON {
		format = config.LogFormatJSON
	}
	return buildLogger(format, os.Stderr)
}

type serverErrorWriter struct{}

func (serverErrorWriter) Write(p []byte) (int, error) {
	oplog.Error(context.Background(), oplog.EventHTTPServer).Str("code", "server_error").Msg("http server error")
	return len(p), nil
}

func serverErrorLogger() *stdlog.Logger {
	return stdlog.New(serverErrorWriter{}, "", 0)
}

// setupLogger initializes the zerolog config
// for the shared logger.
func (a *app) setupLogger() {
	log.Logger = buildLogger(a.conf.Log.Format, os.Stderr)
	level, err := zerolog.ParseLevel(a.conf.Log.Level)
	if err != nil {
		log.Error().Str("event", oplog.EventConfig).
			Str("code", "invalid_log_level").
			Str("error_type", oplog.ErrorType(err)).
			Msg("invalid log level, falling back to info")
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	} else {
		zerolog.SetGlobalLevel(level)
	}
}
