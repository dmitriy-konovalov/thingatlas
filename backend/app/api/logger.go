package main

import (
	"bytes"
	"io"
	"os"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	appotel "github.com/sysadminsmedia/homebox/backend/internal/sys/otel"
)

// defaultEventWriter guarantees the JSON contract even for records written by
// older call sites that do not name an event. A record without an event gets
// the stable fallback app.log; a named event is left untouched.
type defaultEventWriter struct {
	out io.Writer
}

func (w defaultEventWriter) Write(p []byte) (int, error) {
	originalLen := len(p)
	if !bytes.Contains(p, []byte(`"event":`)) {
		p = addDefaultEvent(p)
	}
	if _, err := w.out.Write(p); err != nil {
		return 0, err
	}
	return originalLen, nil
}

func addDefaultEvent(data []byte) []byte {
	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		if len(line) == 0 || line[0] != '{' || bytes.Contains(line, []byte(`"event":`)) {
			continue
		}
		out := make([]byte, 0, len(line)+len(oplog.EventAppLog)+12)
		out = append(out, '{')
		out = append(out, `"event":"`...)
		out = append(out, oplog.EventAppLog...)
		out = append(out, `",`...)
		out = append(out, line[1:]...)
		lines[i] = out
	}
	return bytes.Join(lines, []byte("\n"))
}

// buildLogger returns the process logger for the configured format. JSON mode
// keeps the machine contract: one object per line on stderr with time, level,
// service and a stable event. Text mode remains the human-readable default.
func buildLogger(format string, out io.Writer) zerolog.Logger {
	if format == config.LogFormatJSON {
		return zerolog.New(defaultEventWriter{out: out}).
			With().Timestamp().Str("service", oplog.Service).Logger()
	}
	return zerolog.New(out).Output(zerolog.ConsoleWriter{Out: out}).
		With().Timestamp().Caller().Logger()
}

// setupLogger initializes the zerolog config
// for the shared logger.
func (a *app) setupLogger() {
	log.Logger = buildLogger(a.conf.Log.Format, os.Stderr)

	level, err := zerolog.ParseLevel(a.conf.Log.Level)
	if err != nil {
		log.Error().Err(err).Str("level", a.conf.Log.Level).Msg("invalid log level, falling back to info")
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	} else {
		zerolog.SetGlobalLevel(level)
	}
}

// setupOtelZerologBridge wires zerolog to emit OTel logs if enabled.
func (a *app) setupOtelZerologBridge() {
	if a == nil || a.otel == nil || !a.otel.IsEnabled() {
		return
	}
	cfg := a.otel.Config()
	if cfg == nil || !cfg.EnableLogging {
		return
	}

	lp := a.otel.LoggerProvider()
	hook := appotel.NewZerologOTelHook(lp, cfg.ServiceName)
	if hook == nil {
		return
	}

	log.Logger = log.Logger.Hook(hook)
}
