package analyticsconsent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultLandingTimeout = 3 * time.Second
	maxContractBody       = 64 << 10
)

// FetchCurrentRevision reads the landing public contract
// GET <LANDING_URL>/analytics/consent/current without caching. Any error,
// non-200 answer or malformed payload is returned as nil so callers show no
// banner and keep analytics off.
func FetchCurrentRevision(ctx context.Context, client *http.Client, landingURL string) *Revision {
	origin := NormalizeLandingURL(landingURL)
	if origin == "" {
		return nil
	}
	if client == nil {
		client = &http.Client{Timeout: defaultLandingTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/analytics/consent/current", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Pragma", "no-cache")
	response, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxContractBody+1))
	if err != nil || len(body) > maxContractBody {
		return nil
	}
	var payload struct {
		RevisionID        string `json:"revisionId"`
		Revision          int64  `json:"revision"`
		PublishedAt       string `json:"publishedAt"`
		LegalRevisionPath string `json:"legalRevisionPath"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil
	}
	if payload.RevisionID == "" || !IsIdentifier(payload.RevisionID) || payload.Revision < 1 {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, payload.PublishedAt); err != nil {
		return nil
	}
	path := payload.LegalRevisionPath
	if path == "" || !strings.HasPrefix(path, "/legal/") || strings.HasPrefix(path, "//") ||
		strings.Contains(path, "\\") || len(path) > 2048 ||
		strings.ContainsAny(path, "\x00\r\n") {
		return nil
	}
	return &Revision{
		RevisionID:        payload.RevisionID,
		Revision:          payload.Revision,
		PublishedAt:       payload.PublishedAt,
		LegalRevisionPath: path,
	}
}
