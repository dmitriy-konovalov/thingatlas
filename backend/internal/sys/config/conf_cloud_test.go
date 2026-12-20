package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	hostedOIDCTestSecret = "secret"
	hostedOIDCTestScope  = "openid email"
	shortTestValue       = "short"
	plainHTTPTestName    = "plain http"
)

// whitespaceErrorText matches the shared URL validator wording.
const whitespaceErrorText = "whitespace"

func TestCloudCorrespondingSourceURLExpandsBuildIdentity(t *testing.T) {
	c := CloudConfig{
		CorrespondingSourceURL: "https://source.example.test/thingatlas/v{version}/tree/{commit}/",
	}

	got := c.CorrespondingSourceURLFor("1.2.3", "0123456789abcdef")

	assert.Equal(t, "https://source.example.test/thingatlas/v1.2.3/tree/0123456789abcdef/", got)
}

func TestCloudCorrespondingSourceURLEmptyWhenNotConfigured(t *testing.T) {
	assert.Empty(t, CloudConfig{}.CorrespondingSourceURLFor("1.2.3", "abc"))
}

func TestValidateCloudCorrespondingSource(t *testing.T) {
	cases := []struct {
		name      string
		url       string
		wantError string
	}{
		{
			name: "repository tree link",
			url:  "https://github.com/dmitriy-konovalov/thingatlas/tree/{commit}",
		},
		{
			name: "release link with version",
			url:  "https://github.com/dmitriy-konovalov/thingatlas/releases/tag/v{version}?commit={commit}",
		},
		{
			name:      "missing",
			url:       "",
			wantError: "must be set",
		},
		{
			name:      "no exact revision placeholder",
			url:       "https://github.com/dmitriy-konovalov/thingatlas/releases/tag/v{version}",
			wantError: "must contain {commit}",
		},
		{
			name:      plainHTTPTestName,
			url:       "http://github.com/dmitriy-konovalov/thingatlas/tree/{commit}",
			wantError: "https URL",
		},
		{
			name:      "credentials",
			url:       "https://user:pass@github.com/dmitriy-konovalov/thingatlas/tree/{commit}",
			wantError: "without credentials",
		},
		{
			name:      "fragment",
			url:       "https://github.com/dmitriy-konovalov/thingatlas/tree/{commit}#readme",
			wantError: "without credentials or a fragment",
		},
		{
			name:      "whitespace",
			url:       "https://github.com/dmitriy-konovalov/thingatlas/tree/{commit} ",
			wantError: whitespaceErrorText,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCloudCorrespondingSource(tc.url)
			if tc.wantError == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestValidateCloudBuildRequiresExactRevision(t *testing.T) {
	c := cloudConfigForValidation()

	require.NoError(t, c.ValidateCloudBuild("0123456789abcdef0123456789abcdef01234567"))

	for _, commit := range []string{"", "HEAD", "head", "local", "LOCAL", "  "} {
		err := c.ValidateCloudBuild(commit)
		require.Error(t, err, "commit %q must be rejected", commit)
		assert.Contains(t, err.Error(), "build commit is not set")
	}

	err := c.ValidateCloudBuild("release-tag")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a Git commit SHA")

	// Self-hosted builds are not required to carry a release revision.
	c.Cloud.Enabled = false
	require.NoError(t, c.ValidateCloudBuild("HEAD"))
}

func TestAttachmentSizeLimitAppliesOnlyToHostedMode(t *testing.T) {
	selfHosted := &Config{}
	assert.Zero(t, selfHosted.AttachmentSizeLimit(), "self-hosted collections keep unlimited attachment storage")

	hosted := &Config{Cloud: CloudConfig{Enabled: true}}
	assert.Equal(t, HostedAttachmentCeilingBytes, hosted.AttachmentSizeLimit())
	assert.Equal(t, HostedAttachmentCeilingBytes, int64(2<<30))
}

func TestValidateCloudRequiresSourceOffer(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud())

	c.Cloud.CorrespondingSourceURL = ""
	err := c.ValidateCloud()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "corresponding_source_url")
}

func TestValidateCloudCabinetURLs(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud(), "absolute HTTPS cabinet addresses are accepted")

	for _, tc := range []struct {
		name       string
		isPassword bool
		url        string
		wantError  string
	}{
		{name: "home is plain http", url: "http://cabinet.example.test/account", wantError: "cloud.cabinet_home_url"},
		{name: "home has credentials", url: "https://user:pass@cabinet.example.test/account", wantError: "without credentials"},
		{name: "password has a fragment", isPassword: true, url: "https://cabinet.example.test/account/password#reset", wantError: "cloud.cabinet_password_url"},
		{name: "password has whitespace", isPassword: true, url: "https://cabinet.example.test/account/password ", wantError: whitespaceErrorText},
		{name: "password is not the stable route", isPassword: true, url: "https://cabinet.example.test/account", wantError: "/account/password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cloudConfigForValidation()
			if tc.isPassword {
				c.Cloud.CabinetPasswordURL = tc.url
			} else {
				c.Cloud.CabinetHomeURL = tc.url
			}
			err := c.ValidateCloud()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestValidateCloudRequiresCabinetURLs(t *testing.T) {
	c := cloudConfigForValidation()
	c.Cloud.CabinetHomeURL = ""
	require.ErrorContains(t, c.ValidateCloud(), "cloud.cabinet_home_url must be set")

	c = cloudConfigForValidation()
	c.Cloud.CabinetPasswordURL = ""
	require.ErrorContains(t, c.ValidateCloud(), "cloud.cabinet_password_url must be set")
}

func TestValidateCloudDocsURL(t *testing.T) {
	c := cloudConfigForValidation()
	c.Cloud.DocsURL = ""
	require.NoError(t, c.ValidateCloud(), "the help address stays optional")

	c = cloudConfigForValidation()
	c.Cloud.DocsURL = "https://help.example.test/docs"
	require.NoError(t, c.ValidateCloud(), "an absolute HTTPS help address is accepted")

	for _, tc := range []struct {
		name      string
		url       string
		wantError string
	}{
		{name: plainHTTPTestName, url: "http://help.example.test/docs", wantError: "cloud.docs_url"},
		{name: "credentials", url: "https://user:pass@help.example.test/docs", wantError: "without credentials"},
		{name: "fragment", url: "https://help.example.test/docs#start", wantError: "without credentials or a fragment"},
		{name: "whitespace", url: "https://help.example.test/docs ", wantError: whitespaceErrorText},
		{name: "query", url: "https://help.example.test/docs?lang=ru", wantError: "must not contain a query"},
		{name: "relative", url: "/docs", wantError: "must be an https URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cloudConfigForValidation()
			c.Cloud.DocsURL = tc.url
			err := c.ValidateCloud()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestSelfHostedConfigIgnoresDocsURL(t *testing.T) {
	// The help address configures hosted documentation only; a self-hosted
	// installation that never reads it must keep starting.
	c := &Config{Cloud: CloudConfig{DocsURL: "not a url"}}
	require.NoError(t, c.ValidateCloud())
}

func TestSelfHostedConfigIgnoresCabinetURLs(t *testing.T) {
	// The cabinet settings configure hosted account links only; they must not
	// reject a self-hosted installation that never reads them.
	c := &Config{Cloud: CloudConfig{CabinetHomeURL: "not a url"}}
	require.NoError(t, c.ValidateCloud())
}

func TestValidateCloudAllowsHostedOIDCLoginAlongsideOptionalLocalLogin(t *testing.T) {
	c := cloudConfigForValidation()
	c.OIDC.Enabled = true
	c.OIDC.IssuerURL = "https://identity.example.test"
	c.OIDC.ClientID = "thingatlas"
	c.OIDC.ClientSecret = hostedOIDCTestSecret
	c.OIDC.Scope = hostedOIDCTestScope
	require.NoError(t, c.ValidateCloud())

	c.Options.AllowLocalLogin = false
	require.NoError(t, c.ValidateCloud(), "hosted identity sign-in may replace local login")
}

func TestValidateCloudRejectsIncompleteHostedOIDC(t *testing.T) {
	c := cloudConfigForValidation()
	c.Options.AllowLocalLogin = false
	c.OIDC.Enabled = true
	c.OIDC.IssuerURL = "http://identity.example.test"
	c.OIDC.ClientID = "thingatlas"
	c.OIDC.ClientSecret = hostedOIDCTestSecret
	c.OIDC.Scope = hostedOIDCTestScope
	require.ErrorContains(t, c.ValidateCloud(), "https URL")

	c.OIDC.IssuerURL = "https://identity.example.test"
	c.OIDC.Scope = "openid"
	require.ErrorContains(t, c.ValidateCloud(), "openid and email")

	c.OIDC.Scope = hostedOIDCTestScope
	c.OIDC.ClientSecret = ""
	require.ErrorContains(t, c.ValidateCloud(), "client_secret")
}

func TestValidateCloudHostedOIDCLogoutRedirect(t *testing.T) {
	c := cloudConfigForValidation()
	c.OIDC.Enabled = true
	c.OIDC.IssuerURL = "https://identity.example.test"
	c.OIDC.ClientID = "thingatlas"
	c.OIDC.ClientSecret = hostedOIDCTestSecret
	c.OIDC.Scope = hostedOIDCTestScope
	c.OIDC.PostLogoutRedirectURL = "https://landing.example.test/"
	require.NoError(t, c.ValidateCloud())

	c.OIDC.PostLogoutRedirectURL = ""
	require.NoError(t, c.ValidateCloud(), "the logout destination stays optional")

	for _, tc := range []struct {
		name      string
		url       string
		wantError string
	}{
		{name: plainHTTPTestName, url: "http://landing.example.test/", wantError: "oidc.post_logout_redirect_url"},
		{name: "credentials", url: "https://user:pass@landing.example.test/", wantError: "without credentials"},
		{name: "fragment", url: "https://landing.example.test/#top", wantError: "without credentials or a fragment"},
		{name: "whitespace", url: "https://landing.example.test/ ", wantError: whitespaceErrorText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cloudConfigForValidation()
			c.OIDC.Enabled = true
			c.OIDC.IssuerURL = "https://identity.example.test"
			c.OIDC.ClientID = "thingatlas"
			c.OIDC.ClientSecret = hostedOIDCTestSecret
			c.OIDC.Scope = hostedOIDCTestScope
			c.OIDC.PostLogoutRedirectURL = tc.url
			err := c.ValidateCloud()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestValidateCloudRequiresAtLeastOneLoginMethod(t *testing.T) {
	c := cloudConfigForValidation()
	c.Options.AllowLocalLogin = false
	c.OIDC.Enabled = false
	err := c.ValidateCloud()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OIDC or local login")
}

func TestValidateCloudRequiresIndependentRevocationJournal(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud())
	c.Cloud.RevocationWriterGeneration = 0
	require.ErrorContains(t, c.ValidateCloud(), "revocation_writer_generation")
	c.Cloud.RevocationJournalURL = ""
	require.ErrorContains(t, c.ValidateCloud(), "revocation_journal_url")

	c = cloudConfigForValidation()
	c.Cloud.RevocationJournalURL = "postgresql://revocation:secret@working.example.test:5432/revocations"
	require.ErrorContains(t, c.ValidateCloud(), "must not share")
}

func TestValidateCloudRequiresInstanceIDAndSeparateCommercialCredential(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud())

	c.Cloud.InstanceID = ""
	require.ErrorContains(t, c.ValidateCloud(), "instance_id must be set")

	c = cloudConfigForValidation()
	c.Cloud.InstanceID = "C303D421-421B-4C4A-964A-586FFB0DDB9A"
	require.ErrorContains(t, c.ValidateCloud(), "lowercase canonical UUID")

	c = cloudConfigForValidation()
	c.Cloud.CommercialToken = ""
	require.ErrorContains(t, c.ValidateCloud(), "commercial_token must be set")

	c = cloudConfigForValidation()
	c.Cloud.CommercialToken = c.Cloud.ServiceToken
	require.ErrorContains(t, c.ValidateCloud(), "must be different from cloud.service_token")

	c = cloudConfigForValidation()
	c.Cloud.CommercialToken = shortTestValue
	require.ErrorContains(t, c.ValidateCloud(), "at least 32 characters")
}

// TestValidateCloudRequiresSeparateUsageCredential keeps the read-only usage
// credential apart from both write credentials so one secret never grants two
// opposite capabilities.
func TestValidateCloudRequiresSeparateUsageCredential(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud())

	c.Cloud.UsageToken = ""
	require.ErrorContains(t, c.ValidateCloud(), "usage_token must be set")

	c = cloudConfigForValidation()
	c.Cloud.UsageToken = shortTestValue
	require.ErrorContains(t, c.ValidateCloud(), "at least 32 characters")

	c = cloudConfigForValidation()
	c.Cloud.UsageToken = c.Cloud.ServiceToken
	require.ErrorContains(t, c.ValidateCloud(), "must be different from cloud.service_token and cloud.commercial_token")

	c = cloudConfigForValidation()
	c.Cloud.UsageToken = c.Cloud.CommercialToken
	require.ErrorContains(t, c.ValidateCloud(), "must be different from cloud.service_token and cloud.commercial_token")
}

func cloudConfigForValidation() *Config {
	return &Config{
		Cloud: CloudConfig{
			Enabled:                    true,
			InstanceID:                 "c303d421-421b-4c4a-964a-586ffb0ddb9a",
			ServiceToken:               "cloud-test-operator-token-0123456789abcdef",
			CommercialToken:            "cloud-test-commercial-token-0123456789abcdef",
			UsageToken:                 "cloud-test-usage-token-0123456789abcdef",
			CorrespondingSourceURL:     "https://source.example.test/thingatlas/tree/{commit}",
			CabinetHomeURL:             "https://cabinet.example.test/account",
			CabinetPasswordURL:         "https://cabinet.example.test/account/password",
			RevocationJournalURL:       "postgresql://journal.example.test/revocations",
			RevocationWriterGeneration: 1,
		},
		Database: Database{
			Driver:           DriverPostgres,
			Host:             "working.example.test",
			Port:             "5432",
			PubSubConnString: "mem://{{ .Topic }}",
		},
		Storage: Storage{ConnString: "file:///var/lib/thingatlas"},
		Options: Options{
			Hostname:        "https://inventory.example.test",
			TrustProxy:      true,
			AllowLocalLogin: true,
		},
		Mailer: MailerConf{
			Host:     "smtp.example.test",
			Port:     587,
			Username: "invites",
			Password: "secret",
			From:     "invites@example.test",
		},
	}
}

func TestValidateCloudRestoreRequiresCompleteBackupIdentity(t *testing.T) {
	cases := []struct {
		name      string
		backupID  string
		point     string
		wantError string
	}{
		{name: "ordinary start"},
		{
			name:     "complete pair",
			backupID: "daily-2026-12-09T02:00:00Z",
			point:    "2026-12-09T02:00:00Z",
		},
		{
			name:      "backup id without point",
			backupID:  "daily-2026-12-09",
			wantError: "must be set together",
		},
		{
			name:      "point without backup id",
			point:     "2026-12-09T02:00:00Z",
			wantError: "must be set together",
		},
		{
			name:      "invalid point",
			backupID:  "daily-2026-12-09",
			point:     "9 December 2026",
			wantError: "RFC 3339",
		},
		{
			name:      "control characters",
			backupID:  "daily\n2026-12-09",
			point:     "2026-12-09T02:00:00Z",
			wantError: "printable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCloudRestore(CloudConfig{RestoreBackupID: tc.backupID, RestoreConsistentPoint: tc.point})
			if tc.wantError == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestCloudRestorePoint(t *testing.T) {
	point, err := CloudConfig{RestoreConsistentPoint: "2026-12-09T02:00:00Z"}.RestorePoint()
	require.NoError(t, err)
	assert.Equal(t, 2026, point.Year())
	assert.Equal(t, 2, point.Hour())

	zero, err := CloudConfig{}.RestorePoint()
	require.NoError(t, err)
	assert.True(t, zero.IsZero())
}

func TestValidateCloudPersonalDataConsent(t *testing.T) {
	valid := CloudConfig{
		Enabled:                         true,
		PersonalDataConsentStatusURL:    "https://portal.example.test/api/service/v1/personal-data-consent/status",
		PersonalDataConsentToken:        "consent-token-0123456789abcdef0123456789",
		PersonalDataConsentURL:          "https://portal.example.test/consent/personal-data",
		PersonalDataConsentLeaseSeconds: 30,
	}
	base := Config{
		Cloud: CloudConfig{
			ServiceToken:    "service-token-0123456789abcdef0123456789",
			CommercialToken: "commercial-token-0123456789abcdef01234",
			UsageToken:      "usage-token-0123456789abcdef0123456789",
		},
		Auth: AuthConfig{APIKeyPepper: "pepper"},
	}

	t.Run("absent group is off", func(t *testing.T) {
		c := base
		require.NoError(t, validateCloudPersonalDataConsent(&c))
		assert.False(t, c.Cloud.PersonalDataConsentEnabled())
	})

	t.Run("complete group is on", func(t *testing.T) {
		c := base
		c.Cloud = valid
		c.Cloud.ServiceToken = base.Cloud.ServiceToken
		c.Cloud.CommercialToken = base.Cloud.CommercialToken
		c.Cloud.UsageToken = base.Cloud.UsageToken
		require.NoError(t, validateCloudPersonalDataConsent(&c))
		assert.True(t, c.Cloud.PersonalDataConsentEnabled())
	})

	cases := []struct {
		name      string
		mutate    func(*CloudConfig)
		wantError string
	}{
		{
			name:      "partial group",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentToken = "" },
			wantError: "must be set together",
		},
		{
			name:      "plain http status",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentStatusURL = "http://portal.example.test/status" },
			wantError: "https URL",
		},
		{
			name:      "wrong consent route",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentURL = "https://portal.example.test/consent/other" },
			wantError: "/consent/personal-data",
		},
		{
			name:      "short token",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentToken = shortTestValue },
			wantError: "at least",
		},
		{
			name:      "shared credential",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentToken = "service-token-0123456789abcdef0123456789" },
			wantError: "must be different from cloud.service_token",
		},
		{
			name:      "zero lease",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentLeaseSeconds = 0 },
			wantError: "between 1 and 300",
		},
		{
			name:      "lease too long",
			mutate:    func(c *CloudConfig) { c.PersonalDataConsentLeaseSeconds = 301 },
			wantError: "between 1 and 300",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			c.Cloud = valid
			c.Cloud.ServiceToken = base.Cloud.ServiceToken
			c.Cloud.CommercialToken = base.Cloud.CommercialToken
			c.Cloud.UsageToken = base.Cloud.UsageToken
			tc.mutate(&c.Cloud)
			err := validateCloudPersonalDataConsent(&c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestValidateCloudMaintenanceReminderConfiguration(t *testing.T) {
	c := cloudConfigForValidation()
	c.Cloud.MaintenanceReminderTimezone = "Europe/Moscow"
	require.NoError(t, c.ValidateCloud(), "a valid IANA timezone is accepted")
	assert.Equal(t, "Europe/Moscow", c.Cloud.MaintenanceReminderLocation().String())

	invalidTZ := cloudConfigForValidation()
	invalidTZ.Cloud.MaintenanceReminderTimezone = "Not/AZone"
	require.ErrorContains(t, invalidTZ.ValidateCloud(), "maintenance_reminder_timezone")

	c = cloudConfigForValidation()
	c.Cloud.IdentityReadIssuerURL = "https://identity.example.test/realms/thingatlas"
	c.Cloud.IdentityReadTokenURL = "https://identity.example.test/realms/thingatlas/protocol/openid-connect/token"
	c.Cloud.IdentityReadUsersURL = "https://identity.example.test/admin/realms/thingatlas/users"
	c.Cloud.IdentityReadClientID = "thingatlas-reader"
	c.Cloud.IdentityReadClientSecret = "reader-secret"
	require.NoError(t, c.ValidateCloud(), "a complete read-only identity client group is accepted")
	assert.True(t, c.Cloud.IdentityReadEnabled())

	partial := cloudConfigForValidation()
	partial.Cloud.IdentityReadIssuerURL = "https://identity.example.test/realms/thingatlas"
	require.ErrorContains(t, partial.ValidateCloud(), "must be set together")

	for name, mutate := range map[string]func(*Config){
		"non-https token url": func(c *Config) { c.Cloud.IdentityReadTokenURL = "http://identity.example.test/token" },
		"token url query":     func(c *Config) { c.Cloud.IdentityReadTokenURL = "https://identity.example.test/token?x=1" },
		"shared service secret": func(c *Config) {
			c.Cloud.IdentityReadClientSecret = c.Cloud.ServiceToken
		},
		"whitespace client id": func(c *Config) { c.Cloud.IdentityReadClientID = "reader id" },
	} {
		t.Run(name, func(t *testing.T) {
			c := cloudConfigForValidation()
			c.Cloud.IdentityReadIssuerURL = "https://identity.example.test/realms/thingatlas"
			c.Cloud.IdentityReadTokenURL = "https://identity.example.test/realms/thingatlas/protocol/openid-connect/token"
			c.Cloud.IdentityReadUsersURL = "https://identity.example.test/admin/realms/thingatlas/users"
			c.Cloud.IdentityReadClientID = "thingatlas-reader"
			c.Cloud.IdentityReadClientSecret = "reader-secret"
			mutate(c)
			require.Error(t, c.ValidateCloud())
		})
	}

	selfHosted := cloudConfigForValidation()
	selfHosted.Cloud.Enabled = false
	selfHosted.Cloud.MaintenanceReminderTimezone = "Not/AZone"
	selfHosted.Cloud.IdentityReadIssuerURL = "http://invalid"
	require.NoError(t, selfHosted.ValidateCloud(), "self-hosted mode ignores hosted reminder settings")
}
