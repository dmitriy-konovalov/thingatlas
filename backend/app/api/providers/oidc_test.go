package providers

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func TestGetBaseURLUsesConfiguredHTTPSOrigin(t *testing.T) {
	provider := &OIDCProvider{options: &config.Options{Hostname: "https://inventory.example.test"}}
	request := httptest.NewRequest("GET", "http://internal.example.test:7745/api/v1/users/login/oidc", nil)

	assert.Equal(t, "https://inventory.example.test", provider.getBaseURL(request))
}

func TestGetBaseURLKeepsLegacyBareHostname(t *testing.T) {
	provider := &OIDCProvider{options: &config.Options{Hostname: "inventory.example.test"}}
	request := httptest.NewRequest("GET", "http://internal.example.test:7745/api/v1/users/login/oidc", nil)

	assert.Equal(t, "http://inventory.example.test", provider.getBaseURL(request))
}

func TestEndSessionURLUsesConfiguredPostLogoutRedirect(t *testing.T) {
	provider := &OIDCProvider{
		config: &config.OIDCConf{
			ClientID:              "thingatlas",
			PostLogoutRedirectURL: "https://landing.example.test/",
		},
		endSessionEndpoint: "https://identity.example.test/realms/user/protocol/openid-connect/logout",
	}

	raw := provider.EndSessionURL("https://inventory.example.test", "id-token", "sid-1")
	parsed, err := url.Parse(raw)
	require.NoError(t, err)
	assert.Equal(t, "https://landing.example.test/", parsed.Query().Get("post_logout_redirect_uri"))
	assert.Equal(t, "id-token", parsed.Query().Get("id_token_hint"))
	assert.Equal(t, "thingatlas", parsed.Query().Get("client_id"))
}

func TestEndSessionURLFallsBackToOriginRoot(t *testing.T) {
	provider := &OIDCProvider{
		config:             &config.OIDCConf{ClientID: "thingatlas"},
		endSessionEndpoint: "https://identity.example.test/realms/user/protocol/openid-connect/logout",
	}

	raw := provider.EndSessionURL("https://inventory.example.test/", "", "sid-1")
	parsed, err := url.Parse(raw)
	require.NoError(t, err)
	assert.Equal(t, "https://inventory.example.test/", parsed.Query().Get("post_logout_redirect_uri"))
	assert.Equal(t, "sid-1", parsed.Query().Get("logout_hint"))
}

func TestCookieDomain(t *testing.T) {
	cases := map[string]string{
		"localhost":             "",
		"localhost:7745":        "",
		"127.0.0.1":             "",
		"127.0.0.1:7745":        "",
		"internal":              "",
		"app.example.test":      "app.example.test",
		"app.example.test:7745": "app.example.test",
	}
	for host, want := range cases {
		t.Run(host, func(t *testing.T) {
			assert.Equal(t, want, CookieDomain(host))
		})
	}
}

func TestSafeReturnPath(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{name: "internal path", in: "/items/abc", want: "/items/abc", ok: true},
		{name: "path and query", in: "/items/abc?tab=details", want: "/items/abc?tab=details", ok: true},
		{name: "path and fragment", in: "/items/abc#details", want: "/items/abc#details", ok: true},
		{name: "root", in: "/", want: "/", ok: true},
		{name: "absolute", in: "https://evil.example.test/steal"},
		{name: "protocol relative", in: "//evil.example.test/steal"},
		{name: "backslash", in: `/\\evil.example.test/steal`},
		{name: "scheme", in: "javascript:alert(1)"},
		{name: "empty", in: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SafeReturnPath(tc.in)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}
