package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateCloudHostedAccountStatus(t *testing.T) {
	base := Config{
		Cloud: CloudConfig{
			ServiceToken:    "service-token-0123456789abcdef0123456789",
			CommercialToken: "commercial-token-0123456789abcdef01234",
			UsageToken:      "usage-token-0123456789abcdef0123456789",
		},
		Auth: AuthConfig{APIKeyPepper: "pepper"},
	}
	valid := base
	valid.Cloud.HostedAccountStatusURL = "https://portal.example.test/api/service/v1/hosted-account/status"
	valid.Cloud.HostedAccountStatusToken = "account-status-token-0123456789abcdef0123456789"
	valid.Cloud.HostedAccountStatusLeaseSeconds = 60

	t.Run("absent is allowed and fails closed at runtime", func(t *testing.T) {
		c := base
		require.NoError(t, validateCloudHostedAccountStatus(&c))
	})
	t.Run("complete group is valid", func(t *testing.T) {
		c := valid
		require.NoError(t, validateCloudHostedAccountStatus(&c))
	})
	cases := []struct {
		name      string
		mutate    func(*CloudConfig)
		wantError string
	}{
		{
			name:      "partial group",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusToken = "" },
			wantError: "must be set together",
		},
		{
			name: plainHTTPTestName,
			mutate: func(c *CloudConfig) {
				c.HostedAccountStatusURL = "http://portal.example.test/api/service/v1/hosted-account/status"
			},
			wantError: "https URL",
		},
		{
			name:      "wrong route",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusURL = "https://portal.example.test/api/service/v1/other" },
			wantError: "/api/service/v1/hosted-account/status",
		},
		{
			name:      "short token",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusToken = shortTestValue },
			wantError: "at least",
		},
		{
			name:      "shared service token",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusToken = base.Cloud.ServiceToken },
			wantError: "must be different from cloud.service_token",
		},
		{
			name: "shared consent token",
			mutate: func(c *CloudConfig) {
				c.PersonalDataConsentToken = valid.Cloud.HostedAccountStatusToken
			},
			wantError: "must be different from cloud.personal_data_consent_token",
		},
		{
			name:      "zero lease",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusLeaseSeconds = 0 },
			wantError: "between 1 and 60",
		},
		{
			name:      "lease above sixty seconds",
			mutate:    func(c *CloudConfig) { c.HostedAccountStatusLeaseSeconds = 61 },
			wantError: "between 1 and 60",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.mutate(&c.Cloud)
			err := validateCloudHostedAccountStatus(&c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestValidateCloudMCPChannelToken(t *testing.T) {
	c := cloudConfigForValidation()
	require.NoError(t, c.ValidateCloud())
	assert.False(t, c.Cloud.MCPEnabled(), "an absent channel token leaves MCP disabled")

	c.Cloud.MCPChannelToken = "mcp-channel-token-0123456789abcdef0123456789"
	require.NoError(t, c.ValidateCloud())
	assert.True(t, c.Cloud.MCPEnabled())
	assert.Equal(t, "127.0.0.1:7746", c.Cloud.MCPInternalAddress())

	c.Cloud.MCPInternalHost = "127.0.0.1"
	c.Cloud.MCPInternalPort = "9446"
	require.NoError(t, c.ValidateCloud())
	assert.Equal(t, "127.0.0.1:9446", c.Cloud.MCPInternalAddress())

	short := cloudConfigForValidation()
	short.Cloud.MCPChannelToken = shortTestValue
	require.ErrorContains(t, short.ValidateCloud(), "at least 32 characters")

	shared := cloudConfigForValidation()
	shared.Cloud.MCPChannelToken = shared.Cloud.ServiceToken
	require.ErrorContains(t, shared.ValidateCloud(), "must be different from cloud.service_token")

	consent := cloudConfigForValidation()
	consent.Cloud.PersonalDataConsentStatusURL = "https://portal.example.test/api/service/v1/personal-data-consent/status"
	consent.Cloud.PersonalDataConsentURL = "https://portal.example.test/consent/personal-data"
	consent.Cloud.PersonalDataConsentLeaseSeconds = 30
	consent.Cloud.PersonalDataConsentToken = "mcp-channel-token-0123456789abcdef0123456789"
	consent.Cloud.MCPChannelToken = consent.Cloud.PersonalDataConsentToken
	require.ErrorContains(t, consent.ValidateCloud(), "must be different from cloud.personal_data_consent_token")

	badPort := cloudConfigForValidation()
	badPort.Cloud.MCPChannelToken = "mcp-channel-token-0123456789abcdef0123456789"
	badPort.Cloud.MCPInternalPort = "not-a-port"
	require.ErrorContains(t, badPort.ValidateCloud(), "must be a TCP port")
}

func TestValidateCloudSubscription(t *testing.T) {
	base := Config{
		Cloud: CloudConfig{
			ServiceToken:    "service-token-0123456789abcdef0123456789",
			CommercialToken: "commercial-token-0123456789abcdef01234",
			UsageToken:      "usage-token-0123456789abcdef0123456789",
		},
		Auth: AuthConfig{APIKeyPepper: "pepper"},
	}
	valid := base
	valid.Cloud.SubscriptionURL = "https://billing.example.test/api/service/v1/current-subscription"
	valid.Cloud.SubscriptionToken = "subscription-token-0123456789abcdef0123456789"

	t.Run("complete group is valid", func(t *testing.T) {
		c := valid
		require.NoError(t, validateCloudSubscription(&c))
	})
	t.Run("partial groups leave the read unavailable", func(t *testing.T) {
		c := valid
		c.Cloud.SubscriptionToken = ""
		require.NoError(t, validateCloudSubscription(&c))
		c = valid
		c.Cloud.SubscriptionURL = ""
		require.NoError(t, validateCloudSubscription(&c))
	})
	cases := []struct {
		name      string
		mutate    func(*CloudConfig)
		wantError string
	}{
		{
			name: plainHTTPTestName,
			mutate: func(c *CloudConfig) {
				c.SubscriptionURL = "http://billing.example.test/api/service/v1/current-subscription"
			},
			wantError: "https URL",
		},
		{
			name:      "wrong route",
			mutate:    func(c *CloudConfig) { c.SubscriptionURL = "https://billing.example.test/api/service/v1/subscription" },
			wantError: "/api/service/v1/current-subscription",
		},
		{
			name: "query",
			mutate: func(c *CloudConfig) {
				c.SubscriptionURL = "https://billing.example.test/api/service/v1/current-subscription?x=1"
			},
			wantError: "must not contain a query",
		},
		{
			name:      "short token",
			mutate:    func(c *CloudConfig) { c.SubscriptionToken = shortTestValue },
			wantError: "at least",
		},
		{
			name:      "shared usage token",
			mutate:    func(c *CloudConfig) { c.SubscriptionToken = base.Cloud.UsageToken },
			wantError: "must be different from cloud.usage_token",
		},
		{
			name: "shared consent token",
			mutate: func(c *CloudConfig) {
				c.PersonalDataConsentToken = valid.Cloud.SubscriptionToken
			},
			wantError: "must be different from cloud.personal_data_consent_token",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.mutate(&c.Cloud)
			err := validateCloudSubscription(&c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}
