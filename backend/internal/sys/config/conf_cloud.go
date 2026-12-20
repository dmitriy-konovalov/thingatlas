package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/google/uuid"
)

// CloudConfig turns on the managed hosted mode. It is off by default so a
// normal self-hosted installation keeps every feature and needs no external
// service. ServiceToken authenticates the operator-only lifecycle service API;
// it is separate from user credentials and from the API key pepper.
// CommercialToken authorizes only commercial snapshot delivery for this
// instance and cannot prepare, close or delete collections or act as a user.
// UsageToken is the read-only credential of the trusted hosted client; it can
// read one profile's commercial usage and cannot deliver snapshots or change
// collections, accounts or memberships. InstanceID is the stable lowercase UUID
// that names this logical instance in the commercial contract and survives
// restarts and restores.
//
// CorrespondingSourceURL is a URL template for the free source offer required
// by AGPLv3 section 13. It must contain {commit} so the published link
// identifies the exact revision that was built and deployed. The optional
// {version} placeholder is replaced with the build version.
//
// CabinetHomeURL and CabinetPasswordURL are the hosted cabinet's account
// screens. The core sends signed-in hosted users to the cabinet for account
// settings instead of keeping a local password form. Both are required in
// cloud mode as absolute HTTPS addresses and stay empty in self-hosted mode.
//
// DocsURL is the optional public HTTPS address of the deployment's own help
// site (for example the Russian ThingAtlas SaaS documentation). When it is set
// in cloud mode, help links point at it instead of the upstream HomeBox site.
// Unset keeps the upstream addresses, and self-hosted mode ignores it.
type CloudConfig struct {
	Enabled         bool   `yaml:"enabled"          conf:"default:false"`
	InstanceID      string `yaml:"instance_id"`
	ServiceToken    string `yaml:"service_token"    conf:"mask"`
	CommercialToken string `yaml:"commercial_token" conf:"mask"`
	UsageToken      string `yaml:"usage_token"      conf:"mask"`
	// MCPChannelToken authenticates the private hosted MCP adapter channel.
	// The token identifies the adapter service only; the App key still
	// authenticates every request. When empty the private MCP listener is not
	// started. MCPInternalHost/Port select the private listener address.
	MCPChannelToken string `yaml:"mcp_channel_token" conf:"mask"`
	MCPInternalHost string `yaml:"mcp_internal_host"`
	MCPInternalPort string `yaml:"mcp_internal_port" conf:"default:7746"`
	// HostedAccountStatusURL, HostedAccountStatusToken and
	// HostedAccountStatusLeaseSeconds configure the cabinet's read-only
	// admission check for hosted App-key owners. Working App-key access fails
	// closed when this source is not configured. A positive answer is shared
	// for at most 60 seconds from the start of the check.
	HostedAccountStatusURL          string `yaml:"hosted_account_status_url"`
	HostedAccountStatusToken        string `yaml:"hosted_account_status_token"         conf:"mask"`
	HostedAccountStatusLeaseSeconds int    `yaml:"hosted_account_status_lease_seconds" conf:"default:60"`
	// SubscriptionURL and SubscriptionToken configure the read-only current
	// subscription projection for the owner's own plan, state and period end.
	// Both must be set to enable the read; a partial pair leaves it unavailable.
	SubscriptionURL            string `yaml:"subscription_url"`
	SubscriptionToken          string `yaml:"subscription_token"           conf:"mask"`
	CorrespondingSourceURL     string `yaml:"corresponding_source_url"`
	CabinetHomeURL             string `yaml:"cabinet_home_url"`
	CabinetPasswordURL         string `yaml:"cabinet_password_url"`
	DocsURL                    string `yaml:"docs_url"`
	RevocationJournalURL       string `yaml:"revocation_journal_url"       conf:"mask"`
	RevocationWriterGeneration int64  `yaml:"revocation_writer_generation"`
	// PersonalDataConsentStatusURL, PersonalDataConsentToken and
	// PersonalDataConsentURL turn on the hosted repeat personal-data consent
	// gate. The core asks the cabinet whether a signed-in hosted identity may
	// keep working and sends a restricted browser to the cabinet's single
	// consent screen. The group is optional so a hosted deployment can enable
	// it after its cross-service check; self-hosted mode never uses it.
	PersonalDataConsentStatusURL    string `yaml:"personal_data_consent_status_url"`
	PersonalDataConsentToken        string `yaml:"personal_data_consent_token"         conf:"mask"`
	PersonalDataConsentURL          string `yaml:"personal_data_consent_url"`
	PersonalDataConsentLeaseSeconds int    `yaml:"personal_data_consent_lease_seconds" conf:"default:30"`
	// RestoreBackupID and RestoreConsistentPoint are set only on the first
	// start of a restored working copy. They identify the consistent backup
	// and start the recovery gate: restored sessions end, queued work is
	// cancelled, files are verified and writes stay closed until the operator
	// reconciles the restored instance.
	RestoreBackupID        string `yaml:"restore_backup_id"`
	RestoreConsistentPoint string `yaml:"restore_consistent_point"`
	// MaintenanceReminderTimezone is the single deployment timezone used to
	// decide the local calendar day and the 08:00 first attempt for hosted
	// morning maintenance email summaries. It is an IANA timezone name.
	MaintenanceReminderTimezone string `yaml:"maintenance_reminder_timezone" conf:"default:UTC"`
	// IdentityReadIssuerURL, IdentityReadTokenURL, IdentityReadUsersURL and the
	// dedicated read-only provider client credentials let the core read a
	// hosted identity's current confirmed email before sending a managed
	// notification. The group is optional so existing cloud deployments keep
	// starting; when enabled all fields are required and the provider client
	// must carry only a read-only users role. Secrets are redacted in config
	// serialization.
	IdentityReadIssuerURL    string `yaml:"identity_read_issuer_url"`
	IdentityReadTokenURL     string `yaml:"identity_read_token_url"`
	IdentityReadUsersURL     string `yaml:"identity_read_users_url"`
	IdentityReadClientID     string `yaml:"identity_read_client_id"`
	IdentityReadClientSecret string `yaml:"identity_read_client_secret" conf:"mask"`
	// Visitor analytics consent and the shared Yandex Metrika counter are
	// shared with the landing. Every setting is optional; the feature stays off
	// (fail closed) unless the whole group is present and valid, and self-hosted
	// mode never uses it. AnalyticsConsentSecretFile is an alternative source for
	// the signing secret, loaded at startup.
	YandexMetrikaCounterID       string `yaml:"yandex_metrika_counter_id"`
	AnalyticsConsentSecret       string `yaml:"analytics_consent_secret"        conf:"mask"`
	AnalyticsConsentSecretFile   string `yaml:"analytics_consent_secret_file"`
	AnalyticsConsentCookieDomain string `yaml:"analytics_consent_cookie_domain"`
	AnalyticsLandingURL          string `yaml:"analytics_landing_url"`
}

const (
	correspondingSourceCommitPlaceholder  = "{commit}"
	correspondingSourceVersionPlaceholder = "{version}"
	defaultMCPInternalPort                = "7746"

	cloudCredentialNameService    = "service_token"
	cloudCredentialNameCommercial = "commercial_token"
	cloudCredentialNameUsage      = "usage_token"
)

// CorrespondingSourceURLFor expands the configured source offer template with
// the running build's version and commit. It returns an empty string when no
// offer is configured, which is the normal self-hosted case.
func (c CloudConfig) CorrespondingSourceURLFor(version, commit string) string {
	if c.CorrespondingSourceURL == "" {
		return ""
	}
	return strings.NewReplacer(
		correspondingSourceVersionPlaceholder, version,
		correspondingSourceCommitPlaceholder, commit,
	).Replace(c.CorrespondingSourceURL)
}

func (c CloudConfig) MarshalJSON() ([]byte, error) {
	type alias CloudConfig
	a := alias(c)
	if a.ServiceToken != "" {
		a.ServiceToken = redactedValue
	}
	if a.CommercialToken != "" {
		a.CommercialToken = redactedValue
	}
	if a.UsageToken != "" {
		a.UsageToken = redactedValue
	}
	if a.MCPChannelToken != "" {
		a.MCPChannelToken = redactedValue
	}
	if a.HostedAccountStatusToken != "" {
		a.HostedAccountStatusToken = redactedValue
	}
	if a.SubscriptionToken != "" {
		a.SubscriptionToken = redactedValue
	}
	if a.PersonalDataConsentToken != "" {
		a.PersonalDataConsentToken = redactedValue
	}
	if a.AnalyticsConsentSecret != "" {
		a.AnalyticsConsentSecret = redactedValue
	}
	if a.IdentityReadClientSecret != "" {
		a.IdentityReadClientSecret = redactedValue
	}
	if a.RevocationJournalURL != "" {
		a.RevocationJournalURL = redactedValue
	}
	return json.Marshal(a)
}

// HostedAttachmentCeilingBytes is the technical per-collection ceiling for
// stored attachment blobs in hosted mode. It is a safety limit, not a plan or
// payment quota: reaching it stops new uploads for that collection while
// reads, deletes and exports keep working. Self-hosted collections do not
// enforce it.
const HostedAttachmentCeilingBytes int64 = 2 << 30 // 2 GiB

// MCPEnabled reports whether the private hosted MCP listener is configured.
// The channel token is optional so hosted installs that do not run the MCP
// adapter keep their existing footprint.
func (c CloudConfig) MCPEnabled() bool {
	return c.Enabled && c.MCPChannelToken != ""
}

// MCPInternalAddress returns the private listener address for the hosted MCP
// interface. An empty host binds loopback only; a deployment with a separate
// adapter sets the private interface/network address explicitly.
func (c CloudConfig) MCPInternalAddress() string {
	host := strings.TrimSpace(c.MCPInternalHost)
	if host == "" {
		host = "127.0.0.1"
	}
	port := strings.TrimSpace(c.MCPInternalPort)
	if port == "" {
		port = defaultMCPInternalPort
	}
	return net.JoinHostPort(host, port)
}

// AttachmentSizeLimit returns the attachment ceiling to enforce for this
// configuration, or 0 when no ceiling applies (self-host).
func (c *Config) AttachmentSizeLimit() int64 {
	if !c.Cloud.Enabled {
		return 0
	}
	return HostedAttachmentCeilingBytes
}

const (
	cloudServiceTokenMinLength = 32
	// apiKeyPrefix is pkgs/hasher.APIKeyPrefix. It is duplicated here to keep
	// the low-level config package free of dependencies on application
	// packages; a service token must never look like a user API key.
	apiKeyPrefix = "hb_"
)

var cloudBuildCommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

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
	if !c.OIDC.Enabled && !c.Options.AllowLocalLogin {
		return errors.New("cloud mode: OIDC or local login must be enabled")
	}
	if c.OIDC.Enabled {
		if err := validateCloudOIDC(c.OIDC); err != nil {
			return err
		}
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

	if err := validateCloudInstanceID(c.Cloud.InstanceID); err != nil {
		return err
	}
	if err := validateCloudCredentials(c); err != nil {
		return err
	}
	if err := validateCloudCorrespondingSource(c.Cloud.CorrespondingSourceURL); err != nil {
		return err
	}
	if err := validateCloudCabinetURLs(c.Cloud); err != nil {
		return err
	}
	if err := validateCloudDocsURL(c.Cloud.DocsURL); err != nil {
		return err
	}
	if err := validateCloudPersonalDataConsent(c); err != nil {
		return err
	}
	if err := validateCloudHostedAccountStatus(c); err != nil {
		return err
	}
	if err := validateCloudSubscription(c); err != nil {
		return err
	}
	if err := validateCloudMCP(c); err != nil {
		return err
	}
	if err := validateCloudJournal(c); err != nil {
		return err
	}
	if err := validateCloudRestore(c.Cloud); err != nil {
		return err
	}
	if err := validateCloudMaintenanceReminders(c); err != nil {
		return err
	}

	return nil
}

func validateCloudJournal(c *Config) error {
	journalURL, err := url.Parse(c.Cloud.RevocationJournalURL)
	if err != nil || (journalURL.Scheme != "postgres" && journalURL.Scheme != "postgresql") ||
		journalURL.Hostname() == "" || journalURL.Path == "" || journalURL.Path == "/" {
		return errors.New("cloud mode: cloud.revocation_journal_url must name a separate PostgreSQL database")
	}
	if samePostgresEndpoint(journalURL, c.Database) {
		return errors.New("cloud mode: cloud.revocation_journal_url must not share the working database host and port")
	}
	if c.Cloud.RevocationWriterGeneration <= 0 {
		return errors.New("cloud mode: cloud.revocation_writer_generation must be positive")
	}
	return nil
}

// MaintenanceReminderLocation returns the configured shared deployment
// timezone. Validation has already checked the value, so an empty or invalid
// value falls back to UTC for callers outside startup validation.
func (c CloudConfig) MaintenanceReminderLocation() *time.Location {
	name := strings.TrimSpace(c.MaintenanceReminderTimezone)
	if name == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// IdentityReadEnabled reports whether the complete read-only identity provider
// client configuration is present. A deployment without it keeps maintenance
// reminders fail-closed: no summary is sent and the saved profile email is
// never used as a fallback recipient.
func (c CloudConfig) IdentityReadEnabled() bool {
	return c.Enabled &&
		strings.TrimSpace(c.IdentityReadIssuerURL) != "" &&
		strings.TrimSpace(c.IdentityReadTokenURL) != "" &&
		strings.TrimSpace(c.IdentityReadUsersURL) != "" &&
		strings.TrimSpace(c.IdentityReadClientID) != "" &&
		strings.TrimSpace(c.IdentityReadClientSecret) != ""
}

func validateCloudMaintenanceReminders(c *Config) error {
	name := strings.TrimSpace(c.Cloud.MaintenanceReminderTimezone)
	if name == "" {
		name = "UTC"
	}
	if _, err := time.LoadLocation(name); err != nil {
		return errors.New("cloud mode: cloud.maintenance_reminder_timezone must be an IANA timezone name")
	}

	issuer := strings.TrimSpace(c.Cloud.IdentityReadIssuerURL)
	tokenURL := strings.TrimSpace(c.Cloud.IdentityReadTokenURL)
	usersURL := strings.TrimSpace(c.Cloud.IdentityReadUsersURL)
	clientID := strings.TrimSpace(c.Cloud.IdentityReadClientID)
	clientSecret := strings.TrimSpace(c.Cloud.IdentityReadClientSecret)
	if issuer == "" && tokenURL == "" && usersURL == "" && clientID == "" && clientSecret == "" {
		return nil
	}
	if issuer == "" || tokenURL == "" || usersURL == "" || clientID == "" || clientSecret == "" {
		return errors.New("cloud mode: cloud.identity_read_issuer_url, cloud.identity_read_token_url, cloud.identity_read_users_url, cloud.identity_read_client_id and cloud.identity_read_client_secret must be set together")
	}
	for _, entry := range []struct{ name, raw string }{
		{"cloud.identity_read_issuer_url", issuer},
		{"cloud.identity_read_token_url", tokenURL},
		{"cloud.identity_read_users_url", usersURL},
	} {
		if err := validateHTTPSConfigURL(entry.name, entry.raw); err != nil {
			return err
		}
		parsed, err := url.Parse(entry.raw)
		if err != nil || parsed.RawQuery != "" {
			return fmt.Errorf("cloud mode: %s must not contain a query", entry.name)
		}
	}
	if strings.ContainsAny(clientID, " \t\r\n") || strings.ContainsAny(clientSecret, " \t\r\n") {
		return errors.New("cloud mode: cloud.identity_read_client_id and cloud.identity_read_client_secret must not contain whitespace")
	}
	for _, other := range []struct{ name, secret string }{
		{cloudCredentialNameService, c.Cloud.ServiceToken},
		{cloudCredentialNameCommercial, c.Cloud.CommercialToken},
		{cloudCredentialNameUsage, c.Cloud.UsageToken},
		{"personal_data_consent_token", c.Cloud.PersonalDataConsentToken},
		{"hosted_account_status_token", c.Cloud.HostedAccountStatusToken},
		{"subscription_token", c.Cloud.SubscriptionToken},
		{"mcp_channel_token", c.Cloud.MCPChannelToken},
		{"oidc.client_secret", c.OIDC.ClientSecret},
	} {
		if clientSecret == other.secret {
			return fmt.Errorf("cloud mode: cloud.identity_read_client_secret must be different from %s", other.name)
		}
	}
	return nil
}

// validateCloudRestore requires the restore identity to be complete. A partial
// pair would either skip the recovery gate silently or gate an ordinary start,
// so it is a configuration error.
func validateCloudRestore(c CloudConfig) error {
	backupID := strings.TrimSpace(c.RestoreBackupID)
	point := strings.TrimSpace(c.RestoreConsistentPoint)
	if backupID == "" && point == "" {
		return nil
	}
	if backupID == "" || point == "" {
		return errors.New("cloud mode: cloud.restore_backup_id and cloud.restore_consistent_point must be set together")
	}
	if utf8.RuneCountInString(backupID) > 255 || strings.ContainsFunc(backupID, func(r rune) bool { return r < 0x20 }) {
		return errors.New("cloud mode: cloud.restore_backup_id must be at most 255 printable bytes")
	}
	if _, err := time.Parse(time.RFC3339, point); err != nil {
		return errors.New("cloud mode: cloud.restore_consistent_point must be an RFC 3339 timestamp")
	}
	return nil
}

// RestorePoint parses the configured consistent point. Callers use it only when
// both restore fields validated successfully.
func (c CloudConfig) RestorePoint() (time.Time, error) {
	if strings.TrimSpace(c.RestoreConsistentPoint) == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, strings.TrimSpace(c.RestoreConsistentPoint))
}

// ValidateCloudBuild makes sure a hosted release can name its exact source.
// The source offer substitutes the build commit, so a binary built without a
// real revision would publish a link that does not identify deployed source.
func (c *Config) ValidateCloudBuild(commit string) error {
	if !c.Cloud.Enabled {
		return nil
	}
	trimmed := strings.TrimSpace(commit)
	if trimmed == "" || strings.EqualFold(trimmed, "head") || strings.EqualFold(trimmed, "local") {
		return errors.New("cloud mode: build commit is not set; build the release with a real revision, for example -ldflags \"-X main.commit=$(git rev-parse HEAD)\"")
	}
	if !cloudBuildCommitPattern.MatchString(trimmed) {
		return fmt.Errorf("cloud mode: build commit %q is not a Git commit SHA", trimmed)
	}
	return nil
}

// validateCloudOIDC rejects a hosted deployment that enables OIDC but cannot
// complete an authorization code flow. Discovery and key retrieval still
// happen at provider startup; this check only removes the most common
// misconfiguration where the process would start with a non-working sign-in
// button.
func validateCloudOIDC(oidc OIDCConf) error {
	issuer := strings.TrimSpace(oidc.IssuerURL)
	if issuer == "" {
		return errors.New("cloud mode: oidc.issuer_url must be set when OIDC is enabled")
	}
	u, err := url.Parse(issuer)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("cloud mode: oidc.issuer_url must be an https URL without credentials or a fragment")
	}
	if strings.TrimSpace(oidc.ClientID) == "" {
		return errors.New("cloud mode: oidc.client_id must be set when OIDC is enabled")
	}
	if strings.TrimSpace(oidc.ClientSecret) == "" {
		return errors.New("cloud mode: oidc.client_secret must be set when OIDC is enabled")
	}

	scopes := strings.Fields(oidc.Scope)
	if !containsString(scopes, "openid") || !containsString(scopes, "email") {
		return errors.New("cloud mode: oidc.scope must include openid and email")
	}
	if (oidc.CabinetRegistrationURL == "") != (oidc.InvitationResumeURL == "") {
		return errors.New("cloud mode: oidc.cabinet_registration_url and oidc.invitation_resume_url must be set together")
	}
	if oidc.CabinetRegistrationURL != "" {
		if err := validateHTTPSConfigURL("oidc.cabinet_registration_url", oidc.CabinetRegistrationURL); err != nil {
			return err
		}
	}
	if oidc.InvitationResumeURL != "" {
		if err := validateHTTPSConfigURL("oidc.invitation_resume_url", oidc.InvitationResumeURL); err != nil {
			return err
		}
	}
	if oidc.PostLogoutRedirectURL != "" {
		if err := validateHTTPSConfigURL("oidc.post_logout_redirect_url", oidc.PostLogoutRedirectURL); err != nil {
			return err
		}
	}
	return nil
}

// validateHTTPSConfigURL accepts only an absolute HTTPS address with a host and
// no embedded credentials or fragment. Invitation continuations cross these
// boundaries, so plaintext or ambiguous URLs are refused.
func validateHTTPSConfigURL(name, raw string) error {
	if strings.ContainsAny(raw, " \t\r\n") {
		return fmt.Errorf("cloud mode: %s must not contain whitespace", name)
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("cloud mode: %s must be an https URL without credentials or a fragment", name)
	}
	return nil
}

// validateCloudCabinetURLs requires the cabinet account addresses that the
// hosted interface links to. They must be absolute HTTPS URLs; the password
// address must name the stable /account/password route agreed with the cabinet.
func validateCloudCabinetURLs(cloud CloudConfig) error {
	for _, entry := range []struct{ name, raw string }{
		{"cloud.cabinet_home_url", cloud.CabinetHomeURL},
		{"cloud.cabinet_password_url", cloud.CabinetPasswordURL},
	} {
		if entry.raw == "" {
			return fmt.Errorf("cloud mode: %s must be set", entry.name)
		}
		if err := validateHTTPSConfigURL(entry.name, entry.raw); err != nil {
			return err
		}
	}

	passwordURL, err := url.Parse(cloud.CabinetPasswordURL)
	if err != nil {
		return fmt.Errorf("cloud mode: cloud.cabinet_password_url is not a valid URL")
	}
	if passwordURL.Path != "/account/password" {
		return errors.New("cloud mode: cloud.cabinet_password_url must point at the /account/password route")
	}
	return nil
}

// PersonalDataConsentEnabled reports whether the hosted repeat personal-data
// consent gate is on. A deployment without the whole group keeps the previous
// behaviour, and self-hosted installations never enable it.
func (c CloudConfig) PersonalDataConsentEnabled() bool {
	return c.Enabled &&
		c.PersonalDataConsentStatusURL != "" &&
		c.PersonalDataConsentToken != "" &&
		c.PersonalDataConsentURL != ""
}

var (
	analyticsCounterPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
	analyticsCookieDomain   = regexp.MustCompile(`^\.?[a-z0-9-]+(?:\.[a-z0-9-]+)*$`)
)

// AnalyticsConsentEnabled reports whether the hosted core advertises the
// shared analytics consent and may load Yandex Metrika. Missing or invalid
// values keep it fail-closed; self-hosted mode always returns false.
func (c CloudConfig) AnalyticsConsentEnabled() bool {
	if !c.Enabled {
		return false
	}
	counter := strings.TrimSpace(c.YandexMetrikaCounterID)
	if !analyticsCounterPattern.MatchString(counter) {
		return false
	}
	secret := strings.TrimSpace(c.AnalyticsConsentSecret)
	if utf8.RuneCountInString(secret) < cloudServiceTokenMinLength {
		return false
	}
	domain := strings.TrimSpace(c.AnalyticsConsentCookieDomain)
	if len(domain) > 253 || !analyticsCookieDomain.MatchString(domain) {
		return false
	}
	landing := strings.TrimSpace(c.AnalyticsLandingURL)
	if landing == "" || strings.ContainsAny(landing, " \t\r\n") {
		return false
	}
	u, err := url.Parse(landing)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return true
}

// resolveAnalyticsConsentSecret loads the signing secret from
// HBOX_CLOUD_ANALYTICS_CONSENT_SECRET_FILE when the direct value is empty.
// A missing or unreadable file leaves the secret empty, so analytics stays
// fail-closed instead of preventing the instance from starting.
func resolveAnalyticsConsentSecret(c *CloudConfig) {
	secret := strings.TrimSpace(c.AnalyticsConsentSecret)
	if secret != "" {
		c.AnalyticsConsentSecret = secret
		return
	}
	path := strings.TrimSpace(c.AnalyticsConsentSecretFile)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	c.AnalyticsConsentSecret = strings.TrimSpace(string(data))
}

// validateCloudPersonalDataConsent accepts either an absent gate or the whole
// group. A partial pair would silently leave one service trusting a different
// state, so it is a configuration error. The status endpoint and the consent
// screen must be absolute HTTPS addresses, and the screen must be the
// cabinet's stable /consent/personal-data route.
func validateCloudPersonalDataConsent(c *Config) error {
	statusURL := strings.TrimSpace(c.Cloud.PersonalDataConsentStatusURL)
	token := strings.TrimSpace(c.Cloud.PersonalDataConsentToken)
	consentURL := strings.TrimSpace(c.Cloud.PersonalDataConsentURL)
	if statusURL == "" && token == "" && consentURL == "" {
		return nil
	}
	if statusURL == "" || token == "" || consentURL == "" {
		return errors.New("cloud mode: cloud.personal_data_consent_status_url, cloud.personal_data_consent_token and cloud.personal_data_consent_url must be set together")
	}
	if err := validateHTTPSConfigURL("cloud.personal_data_consent_status_url", statusURL); err != nil {
		return err
	}
	if err := validateHTTPSConfigURL("cloud.personal_data_consent_url", consentURL); err != nil {
		return err
	}
	parsed, err := url.Parse(consentURL)
	if err != nil {
		return errors.New("cloud mode: cloud.personal_data_consent_url is not a valid URL")
	}
	if parsed.Path != "/consent/personal-data" {
		return errors.New("cloud mode: cloud.personal_data_consent_url must point at the /consent/personal-data route")
	}
	if err := validateCloudToken("personal_data_consent_token", token, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	for _, other := range []struct{ name, token string }{
		{cloudCredentialNameService, c.Cloud.ServiceToken},
		{cloudCredentialNameCommercial, c.Cloud.CommercialToken},
		{cloudCredentialNameUsage, c.Cloud.UsageToken},
		{"hosted_account_status_token", c.Cloud.HostedAccountStatusToken},
		{"subscription_token", c.Cloud.SubscriptionToken},
	} {
		if token == other.token {
			return fmt.Errorf("cloud mode: cloud.personal_data_consent_token must be different from cloud.%s", other.name)
		}
	}
	if c.Cloud.PersonalDataConsentLeaseSeconds < 1 || c.Cloud.PersonalDataConsentLeaseSeconds > 300 {
		return errors.New("cloud mode: cloud.personal_data_consent_lease_seconds must be between 1 and 300")
	}
	return nil
}

// validateCloudHostedAccountStatus accepts either an absent status source or
// the whole group. The route must be the cabinet's read-only account-status
// endpoint, the token must differ from every other cloud credential, and the
// lease must stay within the 60-second contract ceiling.
func validateCloudHostedAccountStatus(c *Config) error {
	statusURL := strings.TrimSpace(c.Cloud.HostedAccountStatusURL)
	token := strings.TrimSpace(c.Cloud.HostedAccountStatusToken)
	if statusURL == "" && token == "" {
		return nil
	}
	if statusURL == "" || token == "" {
		return errors.New("cloud mode: cloud.hosted_account_status_url and cloud.hosted_account_status_token must be set together")
	}
	if err := validateHTTPSConfigURL("cloud.hosted_account_status_url", statusURL); err != nil {
		return err
	}
	parsed, err := url.Parse(statusURL)
	if err != nil || parsed.Path != "/api/service/v1/hosted-account/status" {
		return errors.New("cloud mode: cloud.hosted_account_status_url must point at the /api/service/v1/hosted-account/status route")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return errors.New("cloud mode: cloud.hosted_account_status_url must not contain a query")
	}
	if err := validateCloudToken("hosted_account_status_token", token, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	for _, other := range []struct{ name, token string }{
		{cloudCredentialNameService, c.Cloud.ServiceToken},
		{cloudCredentialNameCommercial, c.Cloud.CommercialToken},
		{cloudCredentialNameUsage, c.Cloud.UsageToken},
		{"personal_data_consent_token", c.Cloud.PersonalDataConsentToken},
		{"subscription_token", c.Cloud.SubscriptionToken},
	} {
		if token == other.token {
			return fmt.Errorf("cloud mode: cloud.hosted_account_status_token must be different from cloud.%s", other.name)
		}
	}
	if c.Cloud.HostedAccountStatusLeaseSeconds < 1 || c.Cloud.HostedAccountStatusLeaseSeconds > 60 {
		return errors.New("cloud mode: cloud.hosted_account_status_lease_seconds must be between 1 and 60")
	}
	return nil
}

// validateCloudSubscription checks the optional read-only current-subscription
// configuration. A partial pair leaves the read unavailable instead of
// failing startup; when both values are present they must be a safe HTTPS
// route and a dedicated credential.
func validateCloudSubscription(c *Config) error {
	subscriptionURL := strings.TrimSpace(c.Cloud.SubscriptionURL)
	token := strings.TrimSpace(c.Cloud.SubscriptionToken)
	if subscriptionURL == "" || token == "" {
		return nil
	}
	if err := validateHTTPSConfigURL("cloud.subscription_url", subscriptionURL); err != nil {
		return err
	}
	parsed, err := url.Parse(subscriptionURL)
	if err != nil || parsed.Path != "/api/service/v1/current-subscription" {
		return errors.New("cloud mode: cloud.subscription_url must point at the /api/service/v1/current-subscription route")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return errors.New("cloud mode: cloud.subscription_url must not contain a query")
	}
	if err := validateCloudToken("subscription_token", token, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	for _, other := range []struct{ name, token string }{
		{cloudCredentialNameService, c.Cloud.ServiceToken},
		{cloudCredentialNameCommercial, c.Cloud.CommercialToken},
		{cloudCredentialNameUsage, c.Cloud.UsageToken},
		{"personal_data_consent_token", c.Cloud.PersonalDataConsentToken},
		{"hosted_account_status_token", c.Cloud.HostedAccountStatusToken},
	} {
		if token == other.token {
			return fmt.Errorf("cloud mode: cloud.subscription_token must be different from cloud.%s", other.name)
		}
	}
	return nil
}

// validateCloudMCP accepts an absent MCP channel configuration, or validates
// the dedicated channel credential and private listener port. The channel
// token must differ from every other cloud credential so one secret never
// grants both the adapter transport and another authority.
func validateCloudMCP(c *Config) error {
	token := c.Cloud.MCPChannelToken
	if token == "" {
		return nil
	}
	if err := validateCloudToken("mcp_channel_token", token, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	for _, other := range []struct{ name, token string }{
		{cloudCredentialNameService, c.Cloud.ServiceToken},
		{cloudCredentialNameCommercial, c.Cloud.CommercialToken},
		{cloudCredentialNameUsage, c.Cloud.UsageToken},
		{"hosted_account_status_token", c.Cloud.HostedAccountStatusToken},
		{"subscription_token", c.Cloud.SubscriptionToken},
		{"personal_data_consent_token", c.Cloud.PersonalDataConsentToken},
		{"analytics_consent_secret", c.Cloud.AnalyticsConsentSecret},
	} {
		if other.token != "" && token == other.token {
			return fmt.Errorf("cloud mode: cloud.mcp_channel_token must be different from cloud.%s", other.name)
		}
	}
	if port := strings.TrimSpace(c.Cloud.MCPInternalPort); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return errors.New("cloud mode: cloud.mcp_internal_port must be a TCP port between 1 and 65535")
		}
	}
	return nil
}

// validateCloudDocsURL accepts an optional help-site address. It is absent in
// the normal case where links keep the upstream HomeBox addresses, so only a
// configured value is checked for an absolute HTTPS address without embedded
// credentials or a fragment.
func validateCloudDocsURL(raw string) error {
	if raw == "" {
		return nil
	}
	if err := validateHTTPSConfigURL("cloud.docs_url", raw); err != nil {
		return err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("cloud mode: cloud.docs_url is not a valid URL")
	}
	if u.ForceQuery || u.RawQuery != "" {
		return errors.New("cloud mode: cloud.docs_url must not contain a query")
	}
	return nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func validateCloudCorrespondingSource(raw string) error {
	if raw == "" {
		return errors.New("cloud mode: cloud.corresponding_source_url must be set so every remote user is offered the exact Corresponding Source")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return errors.New("cloud mode: cloud.corresponding_source_url must not contain whitespace")
	}
	if !strings.Contains(raw, correspondingSourceCommitPlaceholder) {
		return fmt.Errorf("cloud mode: cloud.corresponding_source_url must contain %s so the offer identifies the exact deployed revision", correspondingSourceCommitPlaceholder)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("cloud mode: cloud.corresponding_source_url is not a valid URL")
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("cloud mode: cloud.corresponding_source_url must be an https URL without credentials or a fragment")
	}

	return nil
}

// samePostgresEndpoint catches the common mistake of giving the journal a
// different database name on the working server. DNS aliases and separate
// clusters on one host still require operator care; docs/hosted-pilot.md asks
// for an independent failure domain.
func samePostgresEndpoint(journal *url.URL, working Database) bool {
	host := strings.Trim(working.Host, "[]")
	if host == "" || !strings.EqualFold(host, journal.Hostname()) {
		return false
	}
	port, journalPort := working.Port, journal.Port()
	if port == "" {
		port = "5432"
	}
	if journalPort == "" {
		journalPort = "5432"
	}
	return port == journalPort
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

func validateCloudInstanceID(id string) error {
	if id == "" {
		return errors.New("cloud mode: cloud.instance_id must be set")
	}
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || parsed.String() != id {
		return errors.New("cloud mode: cloud.instance_id must be a lowercase canonical UUID")
	}
	return nil
}

// validateCloudCredentials requires every service credential. Each one covers
// one direction of the service API and must stay distinct from the others.
func validateCloudCredentials(c *Config) error {
	if err := validateCloudServiceToken(c); err != nil {
		return err
	}
	if err := validateCloudCommercialToken(c); err != nil {
		return err
	}
	return validateCloudUsageToken(c)
}

func validateCloudServiceToken(c *Config) error {
	return validateCloudToken(cloudCredentialNameService, c.Cloud.ServiceToken, c.Auth.APIKeyPepper)
}

func validateCloudCommercialToken(c *Config) error {
	if err := validateCloudToken(cloudCredentialNameCommercial, c.Cloud.CommercialToken, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	if c.Cloud.CommercialToken == c.Cloud.ServiceToken {
		return errors.New("cloud mode: cloud.commercial_token must be different from cloud.service_token")
	}
	return nil
}

// validateCloudUsageToken keeps the read-only usage credential distinct from
// both write credentials. One shared secret would let a read client deliver
// snapshots, and a delivery client read another profile's usage.
func validateCloudUsageToken(c *Config) error {
	if err := validateCloudToken(cloudCredentialNameUsage, c.Cloud.UsageToken, c.Auth.APIKeyPepper); err != nil {
		return err
	}
	if c.Cloud.UsageToken == c.Cloud.ServiceToken || c.Cloud.UsageToken == c.Cloud.CommercialToken {
		return errors.New("cloud mode: cloud.usage_token must be different from cloud.service_token and cloud.commercial_token")
	}
	return nil
}

func validateCloudToken(name, token, apiKeyPepper string) error {
	if token == "" {
		return fmt.Errorf("cloud mode: cloud.%s must be set", name)
	}
	if len(token) < cloudServiceTokenMinLength {
		return fmt.Errorf("cloud mode: cloud.%s must be at least %d characters; generate one with `openssl rand -base64 48`", name, cloudServiceTokenMinLength)
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return fmt.Errorf("cloud mode: cloud.%s must not contain whitespace", name)
	}
	if strings.HasPrefix(strings.ToLower(token), apiKeyPrefix) {
		return fmt.Errorf("cloud mode: cloud.%s must not use the user API key prefix %q", name, apiKeyPrefix)
	}
	if token == apiKeyPepper {
		return fmt.Errorf("cloud mode: cloud.%s must be different from auth.api_key_pepper", name)
	}
	return nil
}
