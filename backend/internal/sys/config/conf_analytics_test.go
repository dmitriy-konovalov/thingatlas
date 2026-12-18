package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ardanlabs/conf/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const analyticsTestSecret = "shared-analytics-consent-test-secret-0123456789"

func analyticsCloudConfig() CloudConfig {
	return CloudConfig{
		Enabled:                      true,
		YandexMetrikaCounterID:       "99999999",
		AnalyticsConsentSecret:       analyticsTestSecret,
		AnalyticsConsentCookieDomain: ".thingatlas.ru",
		AnalyticsLandingURL:          "https://landing.example.test",
	}
}

func TestHostedAnalyticsConsentRequiresWholeValidGroup(t *testing.T) {
	require.True(t, analyticsCloudConfig().AnalyticsConsentEnabled())

	disabled := analyticsCloudConfig()
	disabled.Enabled = false
	assert.False(t, disabled.AnalyticsConsentEnabled(), "standalone mode never enables analytics")

	cases := []struct {
		name   string
		mutate func(*CloudConfig)
	}{
		{name: "counter missing", mutate: func(c *CloudConfig) { c.YandexMetrikaCounterID = "" }},
		{name: "counter not numeric", mutate: func(c *CloudConfig) { c.YandexMetrikaCounterID = "abc" }},
		{name: "counter zero", mutate: func(c *CloudConfig) { c.YandexMetrikaCounterID = "0" }},
		{name: "secret missing", mutate: func(c *CloudConfig) { c.AnalyticsConsentSecret = "" }},
		{name: "secret too short", mutate: func(c *CloudConfig) { c.AnalyticsConsentSecret = shortTestValue }},
		{name: "negative secret length", mutate: func(c *CloudConfig) { c.AnalyticsConsentSecret = "1234567890123456789012345678901" }},
		{name: "domain missing", mutate: func(c *CloudConfig) { c.AnalyticsConsentCookieDomain = "" }},
		{name: "domain invalid", mutate: func(c *CloudConfig) { c.AnalyticsConsentCookieDomain = "bad domain" }},
		{name: "landing missing", mutate: func(c *CloudConfig) { c.AnalyticsLandingURL = "" }},
		{name: "landing invalid", mutate: func(c *CloudConfig) { c.AnalyticsLandingURL = "landing.example.test" }},
		{name: "landing query", mutate: func(c *CloudConfig) { c.AnalyticsLandingURL = "https://landing.example.test/?x=1" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := analyticsCloudConfig()
			tc.mutate(&cfg)
			assert.False(t, cfg.AnalyticsConsentEnabled())
		})
	}
}

func TestAnalyticsConsentSecretFileResolution(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "analytics-secret")
	require.NoError(t, os.WriteFile(path, []byte(analyticsTestSecret+"\n"), 0o600))

	c := CloudConfig{AnalyticsConsentSecretFile: path}
	resolveAnalyticsConsentSecret(&c)
	assert.Equal(t, analyticsTestSecret, c.AnalyticsConsentSecret)

	direct := CloudConfig{
		AnalyticsConsentSecret:     "direct-secret-0123456789abcdef0123456789",
		AnalyticsConsentSecretFile: path,
	}
	resolveAnalyticsConsentSecret(&direct)
	assert.Equal(t, "direct-secret-0123456789abcdef0123456789", direct.AnalyticsConsentSecret,
		"an explicit value wins over the file")

	missing := CloudConfig{AnalyticsConsentSecretFile: filepath.Join(dir, "missing")}
	resolveAnalyticsConsentSecret(&missing)
	assert.Empty(t, missing.AnalyticsConsentSecret, "an unreadable file keeps analytics fail-closed")
}

func TestHostedAnalyticsEnvironmentNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "analytics-secret")
	require.NoError(t, os.WriteFile(path, []byte(analyticsTestSecret+"\n"), 0o600))
	t.Setenv("HBOX_CLOUD_ENABLED", "true")
	t.Setenv("HBOX_CLOUD_YANDEX_METRIKA_COUNTER_ID", "99999999")
	t.Setenv("HBOX_CLOUD_ANALYTICS_CONSENT_SECRET", "")
	t.Setenv("HBOX_CLOUD_ANALYTICS_CONSENT_SECRET_FILE", path)
	t.Setenv("HBOX_CLOUD_ANALYTICS_CONSENT_COOKIE_DOMAIN", ".thingatlas.example")
	t.Setenv("HBOX_CLOUD_ANALYTICS_LANDING_URL", "https://landing.example.test")

	var cfg struct {
		Cloud CloudConfig
	}
	_, err := conf.Parse("HBOX", &cfg)
	require.NoError(t, err)
	resolveAnalyticsConsentSecret(&cfg.Cloud)

	assert.Equal(t, "99999999", cfg.Cloud.YandexMetrikaCounterID)
	assert.Equal(t, ".thingatlas.example", cfg.Cloud.AnalyticsConsentCookieDomain)
	assert.Equal(t, "https://landing.example.test", cfg.Cloud.AnalyticsLandingURL)
	assert.True(t, cfg.Cloud.AnalyticsConsentEnabled())
}

func TestCloudConfigRedactsAnalyticsConsentSecret(t *testing.T) {
	c := CloudConfig{AnalyticsConsentSecret: analyticsTestSecret}
	out, err := json.Marshal(c)
	require.NoError(t, err)
	assert.NotContains(t, string(out), analyticsTestSecret)
	assert.Contains(t, string(out), redactedValue)
}
