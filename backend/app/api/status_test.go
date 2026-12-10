package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
)

const statusTestVersion = "v1.2.3"

func TestCloudStatusOffersCorrespondingSourceForDeployedBuild(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.CorrespondingSourceURL = "https://source.example.test/thingatlas/tree/{commit}/releases/{version}"

	summary := requestStatus(t, a, v1.Build{
		Version: statusTestVersion,
		Commit:  "0123456789abcdef0123456789abcdef01234567",
	})

	require.True(t, summary.Cloud)
	require.NotNil(t, summary.CorrespondingSource)
	assert.Equal(t, "https://source.example.test/thingatlas/tree/0123456789abcdef0123456789abcdef01234567/releases/v1.2.3", summary.CorrespondingSource.URL)
	assert.Equal(t, statusTestVersion, summary.CorrespondingSource.Version)
	assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", summary.CorrespondingSource.Commit)

	unknown := requestStatus(t, a, v1.Build{Version: statusTestVersion})
	assert.Nil(t, unknown.CorrespondingSource, "a build without a commit must not advertise an unknown revision")
}

func TestSelfHostedStatusOmitsCorrespondingSource(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.CorrespondingSourceURL = "https://source.example.test/thingatlas/tree/{commit}"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion, Commit: "HEAD"})

	assert.False(t, summary.Cloud)
	assert.Nil(t, summary.CorrespondingSource)
}

func TestHostedStatusPublishesConfiguredCabinetLinks(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.CabinetHomeURL = "https://cabinet.example.test/account"
	a.conf.Cloud.CabinetPasswordURL = "https://cabinet.example.test/account/password"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	require.True(t, summary.Cloud)
	require.NotNil(t, summary.Cabinet)
	assert.Equal(t, "https://cabinet.example.test/account", summary.Cabinet.HomeURL)
	assert.Equal(t, "https://cabinet.example.test/account/password", summary.Cabinet.PasswordURL)
}

func TestSelfHostedStatusOmitsCabinetLinks(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.CabinetHomeURL = "https://cabinet.example.test/account"
	a.conf.Cloud.CabinetPasswordURL = "https://cabinet.example.test/account/password"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	assert.False(t, summary.Cloud)
	assert.Nil(t, summary.Cabinet, "self-hosted clients must not learn about a cabinet")
}

func TestHostedStatusPublishesConfiguredDocsURL(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.DocsURL = "https://help.example.test/docs"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	require.True(t, summary.Cloud)
	require.NotNil(t, summary.Docs)
	assert.Equal(t, "https://help.example.test/docs", summary.Docs.URL)
}

func TestHostedStatusOmitsDocsURLWhenNotConfigured(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	require.True(t, summary.Cloud)
	assert.Nil(t, summary.Docs, "an unset help address must leave the upstream links in place")
}

func TestSelfHostedStatusOmitsDocsURL(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.DocsURL = "https://help.example.test/docs"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	assert.False(t, summary.Cloud)
	assert.Nil(t, summary.Docs, "self-hosted clients keep the upstream HomeBox help links")
}

func requestStatus(t *testing.T, a *app, build v1.Build) v1.APISummary {
	t.Helper()

	controller := v1.NewControllerV1(a.services, a.repos, a.bus, a.conf)
	handler := controller.HandleBase(func() bool { return true }, build)

	response := httptest.NewRecorder()
	require.NoError(t, handler(response, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	var summary v1.APISummary
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &summary))
	return summary
}

func TestHostedStatusReportsThePersonalDataConsentGate(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.PersonalDataConsentStatusURL = "https://cabinet.example.test/api/service/v1/personal-data-consent/status"
	a.conf.Cloud.PersonalDataConsentToken = "consent-token-0123456789abcdef0123456789"
	a.conf.Cloud.PersonalDataConsentURL = "https://cabinet.example.test/consent/personal-data"
	a.conf.Cloud.PersonalDataConsentLeaseSeconds = 30

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	assert.True(t, summary.PersonalDataConsent)
}

func TestSelfHostedStatusOmitsThePersonalDataConsentGate(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.PersonalDataConsentStatusURL = "https://cabinet.example.test/api/service/v1/personal-data-consent/status"
	a.conf.Cloud.PersonalDataConsentToken = "consent-token-0123456789abcdef0123456789"
	a.conf.Cloud.PersonalDataConsentURL = "https://cabinet.example.test/consent/personal-data"

	summary := requestStatus(t, a, v1.Build{Version: statusTestVersion})

	assert.False(t, summary.PersonalDataConsent)
}
