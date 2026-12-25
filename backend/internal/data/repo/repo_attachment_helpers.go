package repo

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
)

// SanitizeAttachmentName applies the existing upload filename rules to a
// client-supplied title. Offline attachment commands use the same sanitizer as
// the ordinary multipart upload handler.
func SanitizeAttachmentName(name string) string {
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "..", "")
	name = strings.ReplaceAll(name, "/", "")
	name = strings.ReplaceAll(name, "\\", "")
	return name
}

// InferAttachmentTypeFromName chooses the default attachment type from the
// filename extension, matching the ordinary upload handler.
func InferAttachmentTypeFromName(name string) attachment.Type {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".tiff", ".avif", ".ico", ".heic", ".jxl":
		return attachment.TypePhoto
	default:
		return attachment.TypeAttachment
	}
}

// ParseExternalAttachmentURL validates the safe HTTP(S) link form accepted by
// external-link attachments. User-info URLs are refused so credentials cannot
// be stored in snapshot metadata.
func ParseExternalAttachmentURL(raw string) (*url.URL, bool) {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return nil, false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return nil, false
	}
	if u.Host == "" || u.User != nil {
		return nil, false
	}
	return u, true
}

// SanitizeExternalAttachmentTitle derives the default link title without query
// parameters, fragments or user information.
func SanitizeExternalAttachmentTitle(raw string) string {
	u, ok := ParseExternalAttachmentURL(raw)
	if !ok {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
