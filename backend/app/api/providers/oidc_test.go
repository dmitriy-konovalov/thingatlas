package providers

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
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
