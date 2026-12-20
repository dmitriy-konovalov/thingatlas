package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	// ErrIdentityReadUnavailable means the identity provider's read-only user
	// source could not be reached or returned an unexpected answer.
	ErrIdentityReadUnavailable = errors.New("identity provider read source is unavailable")
	// ErrIdentityReadUnverified means the provider has no current confirmed
	// email for the hosted identity, so no notification may be sent.
	ErrIdentityReadUnverified = errors.New("identity provider has no current verified email")
	// ErrIdentityReadMissing means the provider has no identity for the exact
	// issuer and subject pair.
	ErrIdentityReadMissing = errors.New("identity provider identity was not found")
	// ErrIdentityReadIssuerMismatch means the requested issuer is not the
	// issuer this configured read client belongs to.
	ErrIdentityReadIssuerMismatch = errors.New("identity issuer does not match the configured read-only client")
)

// IdentityContact is the current recipient information read from the identity
// provider immediately before a managed email send.
type IdentityContact struct {
	Email         string
	EmailVerified bool
}

// IdentityContactReader reads the current confirmed email for one hosted
// identity key. Implementations must never fall back to a saved profile email.
type IdentityContactReader interface {
	ReadCurrentEmail(ctx context.Context, issuer, subject string) (IdentityContact, error)
}

// IdentityReadSettings configures the dedicated read-only server client of
// the identity provider. The client authenticates with client_credentials and
// calls the provider's user lookup by subject (Keycloak Admin REST API users
// endpoint). The deployment grants this client only a read-only users role.
type IdentityReadSettings struct {
	Issuer       string
	TokenURL     string
	UsersURL     string
	ClientID     string
	ClientSecret string
	Timeout      time.Duration
	Client       *http.Client
	Now          func() time.Time
}

// IdentityReadClient is the server-side read-only identity provider client.
// It caches only its own service access token in memory; recipient emails are
// read fresh on every call and never stored in the log or database.
type IdentityReadClient struct {
	settings IdentityReadSettings
	client   *http.Client
	now      func() time.Time

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewIdentityReadClient constructs the read-only provider client. A zero
// timeout defaults to five seconds and a nil clock uses the wall clock.
func NewIdentityReadClient(settings IdentityReadSettings) *IdentityReadClient {
	if settings.Timeout <= 0 {
		settings.Timeout = 5 * time.Second
	}
	if settings.Now == nil {
		settings.Now = time.Now
	}
	if settings.Client == nil {
		settings.Client = &http.Client{Timeout: settings.Timeout}
	}
	return &IdentityReadClient{
		settings: settings,
		client:   settings.Client,
		now:      settings.Now,
	}
}

func (c *IdentityReadClient) ReadCurrentEmail(ctx context.Context, issuer, subject string) (IdentityContact, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(subject) == "" {
		return IdentityContact{}, ErrIdentityReadMissing
	}
	if issuer != c.settings.Issuer {
		return IdentityContact{}, ErrIdentityReadIssuerMismatch
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.token(ctx)
		if err != nil {
			return IdentityContact{}, err
		}
		endpoint := strings.TrimRight(c.settings.UsersURL, "/") + "/" + url.PathEscape(subject)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return IdentityContact{}, fmt.Errorf("%w: %w", ErrIdentityReadUnavailable, err)
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Authorization", "Bearer "+token)

		response, err := c.client.Do(request)
		if err != nil {
			return IdentityContact{}, fmt.Errorf("%w: %w", ErrIdentityReadUnavailable, err)
		}
		if response.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = response.Body.Close()
			c.clearToken()
			lastErr = ErrIdentityReadUnavailable
			continue
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode == http.StatusNotFound {
			return IdentityContact{}, ErrIdentityReadMissing
		}
		if response.StatusCode != http.StatusOK {
			return IdentityContact{}, fmt.Errorf("%w: HTTP %d", ErrIdentityReadUnavailable, response.StatusCode)
		}

		var payload struct {
			ID            string `json:"id"`
			Email         string `json:"email"`
			EmailVerified *bool  `json:"emailVerified"`
			EmailSnake    *bool  `json:"email_verified"`
		}
		decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
		if err := decoder.Decode(&payload); err != nil {
			return IdentityContact{}, fmt.Errorf("%w: invalid response", ErrIdentityReadUnavailable)
		}
		if payload.ID != "" && payload.ID != subject {
			return IdentityContact{}, ErrIdentityReadMissing
		}
		verified := payload.EmailVerified
		if verified == nil {
			verified = payload.EmailSnake
		}
		email := strings.TrimSpace(payload.Email)
		if verified == nil || !*verified || !validRecipientEmail(email) {
			return IdentityContact{}, ErrIdentityReadUnverified
		}
		return IdentityContact{Email: email, EmailVerified: true}, nil
	}
	if lastErr != nil {
		return IdentityContact{}, lastErr
	}
	return IdentityContact{}, ErrIdentityReadUnavailable
}

func validRecipientEmail(email string) bool {
	if email == "" || len(email) > 320 || strings.ContainsAny(email, "\r\n\t\x00") {
		return false
	}
	parsed, err := mail.ParseAddress(email)
	return err == nil && parsed.Address == email && parsed.Name == ""
}

func (c *IdentityReadClient) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.accessToken != "" && c.now().Before(c.tokenExpiry) {
		token := c.accessToken
		c.mu.Unlock()
		return token, nil
	}
	c.mu.Unlock()

	form := url.Values{"grant_type": {"client_credentials"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.settings.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrIdentityReadUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.SetBasicAuth(c.settings.ClientID, c.settings.ClientSecret)

	response, err := c.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrIdentityReadUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: token HTTP %d", ErrIdentityReadUnavailable, response.StatusCode)
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&payload); err != nil {
		return "", fmt.Errorf("%w: invalid token response", ErrIdentityReadUnavailable)
	}
	if strings.TrimSpace(payload.AccessToken) == "" {
		return "", fmt.Errorf("%w: empty access token", ErrIdentityReadUnavailable)
	}
	ttl := time.Duration(payload.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Minute
	}
	if ttl > 2*time.Minute {
		ttl -= 30 * time.Second
	}

	c.mu.Lock()
	c.accessToken = payload.AccessToken
	c.tokenExpiry = c.now().Add(ttl)
	c.mu.Unlock()
	return payload.AccessToken, nil
}

func (c *IdentityReadClient) clearToken() {
	c.mu.Lock()
	c.accessToken = ""
	c.tokenExpiry = time.Time{}
	c.mu.Unlock()
}
