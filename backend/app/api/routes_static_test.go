package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSPAHandlerPublishesDeploymentThemeMode(t *testing.T) {
	staticFS := fstest.MapFS{
		"static/public/index.html": &fstest.MapFile{Data: []byte("<!doctype html><div id=\"__nuxt\"></div>")},
	}

	tests := []struct {
		name   string
		hosted bool
		want   string
	}{
		{name: "hosted", hosted: true, want: "hosted"},
		{name: "self-hosted", hosted: false, want: "self-hosted"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler := notFoundHandler(staticFS, tc.hosted)

			require.NoError(t, handler(response, httptest.NewRequest(http.MethodGet, "/home", nil)))
			require.Equal(t, http.StatusOK, response.Code)
			assert.Contains(t, response.Body.String(), "__nuxt")

			cookies := response.Result().Cookies()
			require.Len(t, cookies, 1)
			assert.Equal(t, deploymentThemeCookie, cookies[0].Name)
			assert.Equal(t, tc.want, cookies[0].Value)
			assert.Equal(t, "/", cookies[0].Path)
			assert.False(t, cookies[0].HttpOnly, "the pre-render bootstrap reads the hint in the browser")
		})
	}
}

func TestSPAHandlerServesExistingStaticFiles(t *testing.T) {
	staticFS := fstest.MapFS{
		"static/public/set-theme.js": &fstest.MapFile{Data: []byte("window.__theme = true;")},
	}

	response := httptest.NewRecorder()
	handler := notFoundHandler(staticFS, true)

	require.NoError(t, handler(response, httptest.NewRequest(http.MethodGet, "/set-theme.js", nil)))
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "__theme")
	assert.Empty(t, response.Result().Cookies(), "static assets must stay cacheable without a deployment cookie")
}
