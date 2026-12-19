package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaintenanceListStatusFilter(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://example.test"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+session.Raw)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	entityResponse := request(http.MethodPost, "/api/v1/entities", `{"name":"Maintenance item"}`)
	require.Equal(t, http.StatusCreated, entityResponse.Code, entityResponse.Body.String())
	var entity struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(entityResponse.Body.Bytes(), &entity))
	require.NotEqual(t, uuid.Nil, entity.ID)

	scheduledResponse := request(http.MethodPost, "/api/v1/entities/"+entity.ID.String()+"/maintenance",
		`{"name":"scheduled entry","scheduledDate":"2099-01-15"}`)
	require.Equal(t, http.StatusCreated, scheduledResponse.Code, scheduledResponse.Body.String())
	completedResponse := request(http.MethodPost, "/api/v1/entities/"+entity.ID.String()+"/maintenance",
		`{"name":"completed entry","completedDate":"2026-12-01"}`)
	require.Equal(t, http.StatusCreated, completedResponse.Code, completedResponse.Body.String())

	t.Run("omitted status returns all entries", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"scheduled entry", "completed entry"},
			maintenanceEntryNames(t, request(http.MethodGet, "/api/v1/maintenance", "")))
	})

	t.Run("both returns all entries", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"scheduled entry", "completed entry"},
			maintenanceEntryNames(t, request(http.MethodGet, "/api/v1/maintenance?status=both", "")))
	})

	t.Run("scheduled returns only scheduled entries", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"scheduled entry"},
			maintenanceEntryNames(t, request(http.MethodGet, "/api/v1/maintenance?status=scheduled", "")))
	})

	t.Run("completed returns only completed entries", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"completed entry"},
			maintenanceEntryNames(t, request(http.MethodGet, "/api/v1/maintenance?status=completed", "")))
	})

	t.Run("invalid status returns bad request with a clear message", func(t *testing.T) {
		response := request(http.MethodGet, "/api/v1/maintenance?status=bad", "")
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())

		var body struct {
			Error string `json:"error"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		assert.NotEmpty(t, body.Error)
		assert.Contains(t, body.Error, "bad")
		assert.Contains(t, body.Error, "scheduled")
		assert.Contains(t, body.Error, "completed")
		assert.Contains(t, body.Error, "both")
	})
}

func maintenanceEntryNames(t *testing.T, response *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var payload []struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	names := make([]string, 0, len(payload))
	for _, entry := range payload {
		names = append(names, entry.Name)
	}
	return names
}
