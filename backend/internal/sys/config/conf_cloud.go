package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// CloudConfig turns on the managed hosted mode. It is off by default so a
// normal self-hosted installation keeps every feature and needs no external
// service. ServiceToken authenticates the operator-only service API; it is
// separate from user credentials and from the API key pepper.
type CloudConfig struct {
	Enabled      bool   `yaml:"enabled"       conf:"default:false"`
	ServiceToken string `yaml:"service_token" conf:"mask"`
}

func (c CloudConfig) MarshalJSON() ([]byte, error) {
	type alias CloudConfig
	a := alias(c)
	if a.ServiceToken != "" {
		a.ServiceToken = redactedValue
	}
	return json.Marshal(a)
}

const (
	cloudServiceTokenMinLength = 32
	// apiKeyPrefix is pkgs/hasher.APIKeyPrefix. It is duplicated here to keep
	// the low-level config package free of dependencies on application
	// packages; a service token must never look like a user API key.
	apiKeyPrefix = "hb_"
)

// ValidateCloud enforces the configuration required by the hosted pilot. It
// intentionally does not require PostgreSQL TLS: the pilot database may be
// reached over a private local network. Storage privacy (bucket or volume ACL)
// is an operator responsibility; this checks only that a persistent private
// backend is configured.
//
// It returns nil for self-hosted installations so their startup behaviour is
// unchanged.
func (c *Config) ValidateCloud() error {
	if !c.Cloud.Enabled {
		return nil
	}

	if c.Demo {
		return errors.New("cloud mode: demo mode must be disabled")
	}
	if c.Debug.Enabled {
		return errors.New("cloud mode: debug mode must be disabled")
	}
	if c.OIDC.Enabled {
		return errors.New("cloud mode: OIDC must be disabled")
	}

	searchDriver := strings.ToLower(strings.TrimSpace(c.Search.Driver))
	if searchDriver != "" && searchDriver != "database" {
		return fmt.Errorf("cloud mode: search.driver must be database, got %q", c.Search.Driver)
	}

	if driver := strings.ToLower(strings.TrimSpace(c.Database.Driver)); driver != DriverPostgres {
		return fmt.Errorf("cloud mode: database.driver must be postgres, got %q", c.Database.Driver)
	}

	if err := validateCloudStorage(c.Storage); err != nil {
		return err
	}
	if c.Database.PubSubConnString != "mem://{{ .Topic }}" {
		return errors.New("cloud mode: database.pubsub_conn_string must be mem://{{ .Topic }}")
	}

	if err := validateCloudOrigin(&c.Options); err != nil {
		return err
	}
	if !c.Mailer.Ready() {
		return errors.New("cloud mode: mailer must be configured for invitations and account recovery")
	}
	if !c.Options.AllowLocalLogin {
		return errors.New("cloud mode: local login must be enabled because OIDC is disabled")
	}

	if err := validateCloudServiceToken(c); err != nil {
		return err
	}

	return nil
}

func validateCloudStorage(storage Storage) error {
	conn := strings.TrimSpace(storage.ConnString)
	if conn == "" {
		return errors.New("cloud mode: storage.conn_string must point to a persistent private backend")
	}

	u, err := url.Parse(conn)
	if err != nil {
		return errors.New("cloud mode: storage.conn_string is not a valid URL")
	}

	switch strings.ToLower(u.Scheme) {
	case "file":
		if u.Path == "" {
			return errors.New("cloud mode: storage.conn_string file path must not be empty")
		}
		return nil
	case "s3", "gcs", "azblob":
		if u.Host == "" {
			return fmt.Errorf("cloud mode: storage.conn_string %s bucket or container must not be empty", u.Scheme)
		}
		return nil
	default:
		return fmt.Errorf("cloud mode: storage.conn_string must use a persistent private backend (file, s3, gcs, azblob), got %q", u.Scheme)
	}
}

func validateCloudOrigin(options *Options) error {
	hostname := options.Hostname
	if hostname == "" || strings.TrimSpace(hostname) != hostname {
		return errors.New("cloud mode: options.hostname must be a non-empty https origin")
	}

	u, err := url.Parse(hostname)
	if err != nil {
		return errors.New("cloud mode: options.hostname is not a valid URL")
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(hostname, "#") ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return errors.New("cloud mode: options.hostname must be an https origin without path, query, or fragment")
	}
	if !options.TrustProxy {
		return errors.New("cloud mode: options.trust_proxy must be enabled because HTTPS is terminated at the external boundary")
	}

	return nil
}

func validateCloudServiceToken(c *Config) error {
	token := c.Cloud.ServiceToken
	if token == "" {
		return errors.New("cloud mode: cloud.service_token must be set")
	}
	if len(token) < cloudServiceTokenMinLength {
		return fmt.Errorf("cloud mode: cloud.service_token must be at least %d characters; generate one with `openssl rand -base64 48`", cloudServiceTokenMinLength)
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return errors.New("cloud mode: cloud.service_token must not contain whitespace")
	}
	if strings.HasPrefix(strings.ToLower(token), apiKeyPrefix) {
		return fmt.Errorf("cloud mode: cloud.service_token must not use the user API key prefix %q", apiKeyPrefix)
	}
	if token == c.Auth.APIKeyPepper {
		return errors.New("cloud mode: cloud.service_token must be different from auth.api_key_pepper")
	}

	return nil
}
