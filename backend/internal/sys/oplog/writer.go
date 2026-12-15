package oplog

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"time"
)

// SafeWriter enforces the operational log contract at the process boundary.
// It parses every emitted line as a JSON object, keeps only allowlisted events
// and allowlisted fields with safe shapes, and writes one contract record per
// input line. Raw errors, stacks, messages, caller paths and arbitrary
// Interface/Msgf payloads cannot cross this writer.
type SafeWriter struct {
	Out io.Writer
	Now func() time.Time
}

var envelopeLevels = map[string]struct{}{
	"trace": {},
	"debug": {},
	"info":  {},
	"warn":  {},
	"error": {},
	"fatal": {},
	"panic": {},
}

func (w *SafeWriter) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *SafeWriter) Write(p []byte) (int, error) {
	originalLen := len(p)
	var out bytes.Buffer

	for _, line := range bytes.Split(p, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		out.Write(w.sanitizeLine(line))
		out.WriteByte('\n')
	}

	if out.Len() > 0 {
		if _, err := w.Out.Write(out.Bytes()); err != nil {
			return 0, err
		}
	}
	return originalLen, nil
}

func (w *SafeWriter) sanitizeLine(line []byte) []byte {
	var raw map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(line))
	if err := decoder.Decode(&raw); err != nil || raw == nil {
		return w.fallbackRecord()
	}
	// Reject trailing data after the first JSON value so one input line can
	// never smuggle a second record into the stream.
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return w.fallbackRecord()
	}

	fields := make(map[string]json.RawMessage, len(raw))
	timeValue := w.defaultTime()
	if rawTime, ok := raw["time"]; ok {
		var text string
		if err := json.Unmarshal(rawTime, &text); err == nil {
			if _, err := time.Parse(time.RFC3339Nano, text); err == nil {
				timeValue = text
			}
		}
	}
	fields["time"] = mustJSON(timeValue)

	level := "info"
	if rawLevel, ok := raw["level"]; ok {
		var text string
		if err := json.Unmarshal(rawLevel, &text); err == nil {
			if _, valid := envelopeLevels[text]; valid {
				level = text
			}
		}
	}
	fields["level"] = mustJSON(level)
	fields["service"] = mustJSON(Service)

	event := EventAppLog
	if rawEvent, ok := raw["event"]; ok {
		var text string
		if err := json.Unmarshal(rawEvent, &text); err == nil && text != "" {
			if IsAllowedEvent(text) {
				event = text
			} else {
				event = EventUnexpected
			}
		}
	}
	fields["event"] = mustJSON(event)

	for name, value := range raw {
		if isEnvelopeField(name) {
			continue
		}
		safe, ok := sanitizeFieldValue(name, value)
		if !ok {
			continue
		}
		fields[name] = safe
	}

	return encodeRecord(fields, []string{"time", "level", "service", "event"})
}

func (w *SafeWriter) defaultTime() string {
	return w.now().UTC().Format(time.RFC3339Nano)
}

func (w *SafeWriter) fallbackRecord() []byte {
	return encodeRecord(map[string]json.RawMessage{
		"time":    mustJSON(w.defaultTime()),
		"level":   mustJSON("error"),
		"service": mustJSON(Service),
		"event":   mustJSON(EventUnexpected),
	}, []string{"time", "level", "service", "event"})
}

func isEnvelopeField(name string) bool {
	switch name {
	case "time", "level", "service", "event":
		return true
	default:
		return false
	}
}

func mustJSON(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return data
}

func encodeRecord(fields map[string]json.RawMessage, first []string) []byte {
	names := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(first))
	for _, name := range first {
		if _, ok := fields[name]; ok {
			names = append(names, name)
			seen[name] = struct{}{}
		}
	}
	var rest []string
	for name := range fields {
		if _, ok := seen[name]; !ok {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	names = append(names, rest...)

	var out bytes.Buffer
	out.WriteByte('{')
	for i, name := range names {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(mustJSON(name))
		out.WriteByte(':')
		out.Write(fields[name])
	}
	out.WriteByte('}')
	return out.Bytes()
}
