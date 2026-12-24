package services

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const (
	legacyLabelOriginsField      = "legacyLabelOrigins"
	maxLegacyLabelOrigins        = 20
	maxLegacyLabelOriginLength   = 512
	legacyLabelOriginHTTPScheme  = "http"
	legacyLabelOriginHTTPSScheme = "https"
)

// normalizeLegacyLabelOrigins validates and canonicalizes the origin list
// stored on a collection. Entries are trimmed, lower-cased, scheme-less hosts
// gain an https:// scheme, and duplicates are removed while order is kept.
func normalizeLegacyLabelOrigins(values []string) ([]string, error) {
	if len(values) > maxLegacyLabelOrigins {
		return nil, validate.NewFieldErrors(validate.NewFieldError(
			legacyLabelOriginsField,
			fmt.Sprintf("at most %d origins are allowed", maxLegacyLabelOrigins),
		))
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		origin, err := normalizeLegacyLabelOrigin(raw)
		if err != nil {
			return nil, validate.NewFieldErrors(validate.NewFieldError(
				legacyLabelOriginsField,
				err.Error(),
			))
		}
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		normalized = append(normalized, origin)
	}

	return normalized, nil
}

func normalizeLegacyLabelOrigin(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("origin must not be empty")
	}
	if len(value) > maxLegacyLabelOriginLength {
		return "", fmt.Errorf("origin must be at most %d characters", maxLegacyLabelOriginLength)
	}
	if strings.ContainsAny(value, "?#") {
		return "", fmt.Errorf("origin %q must not include a query or fragment", raw)
	}

	candidate := value
	if !strings.Contains(value, "://") {
		if scheme, ok := schemeWithoutSlashes(value); ok {
			return "", fmt.Errorf("origin %q uses unsupported scheme %q", raw, scheme)
		}
		candidate = "https://" + value
	}

	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", fmt.Errorf("origin %q is not a valid URL", raw)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != legacyLabelOriginHTTPScheme && scheme != legacyLabelOriginHTTPSScheme {
		return "", fmt.Errorf("origin %q must use http or https", raw)
	}
	if parsed.Opaque != "" {
		return "", fmt.Errorf("origin %q is not a valid URL", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("origin %q must not include user information", raw)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("origin %q must include a host", raw)
	}
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawPath != "" {
		return "", fmt.Errorf("origin %q must not include a path", raw)
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawFragment != "" {
		return "", fmt.Errorf("origin %q must not include a query or fragment", raw)
	}

	host := strings.ToLower(parsed.Host)
	if !validOriginHost(host, parsed.Hostname()) {
		return "", fmt.Errorf("origin %q contains an invalid host", raw)
	}
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", fmt.Errorf("origin %q contains an invalid port", raw)
		}
	} else if strings.HasSuffix(host, ":") {
		return "", fmt.Errorf("origin %q contains an invalid port", raw)
	}

	return scheme + "://" + host, nil
}

func validOriginHost(rawHost, hostname string) bool {
	if hostname == "" {
		return false
	}
	if ip := net.ParseIP(hostname); ip != nil {
		return !strings.Contains(hostname, ":") || strings.HasPrefix(rawHost, "[")
	}
	if strings.ContainsAny(hostname, ":[]") {
		return false
	}
	hostname = strings.TrimSuffix(hostname, ".")
	if hostname == "" || len(hostname) > 253 {
		return false
	}
	labels := strings.Split(hostname, ".")
	allNumeric := true
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			default:
				return false
			}
		}
		for _, r := range label {
			if r < '0' || r > '9' {
				allNumeric = false
				break
			}
		}
	}
	return !allNumeric
}

// schemeWithoutSlashes detects scheme-like prefixes (for example ftp: or
// javascript:) while leaving host:port inputs such as localhost:7745 alone.
func schemeWithoutSlashes(value string) (string, bool) {
	i := strings.IndexByte(value, ':')
	if i <= 0 {
		return "", false
	}
	prefix := value[:i]
	if !validSchemeName(prefix) {
		return "", false
	}
	if port := value[i+1:]; port != "" && allDigits(port) {
		return "", false
	}
	return strings.ToLower(prefix), true
}

func validSchemeName(value string) bool {
	for i, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case i > 0 && (r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return value != ""
}

func allDigits(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
