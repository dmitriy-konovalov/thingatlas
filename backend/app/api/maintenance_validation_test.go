package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func maintenanceJSONRequest(t *testing.T, router http.Handler, method, path, token, body string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://example.test"+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, wantStatus, response.Code, "%s %s: %s", method, path, response.Body.String())
	return response
}

func TestMaintenanceEntryDatesReturnClientErrors(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)

	var entity struct {
		ID uuid.UUID `json:"id"`
	}
	createdEntity := maintenanceJSONRequest(t, router, http.MethodPost, "/api/v1/entities", session.Raw,
		`{"name":"Camera"}`, http.StatusCreated)
	require.NoError(t, json.Unmarshal(createdEntity.Body.Bytes(), &entity))
	require.NotEqual(t, uuid.Nil, entity.ID)

	maintenancePath := fmt.Sprintf("/api/v1/entities/%s/maintenance", entity.ID)

	missingDates := maintenanceJSONRequest(t, router, http.MethodPost, maintenancePath, session.Raw,
		`{"name":"Oil change","completedDate":"","scheduledDate":"","description":"","cost":"0"}`,
		http.StatusUnprocessableEntity)
	assert.Contains(t, missingDates.Body.String(), "either completedDate or scheduledDate must be set")

	maintenanceJSONRequest(t, router, http.MethodPost, maintenancePath, session.Raw,
		`{"name":"Oil change","completedDate":"not-a-date","scheduledDate":"","description":"","cost":"0"}`,
		http.StatusBadRequest)

	var entry struct {
		ID uuid.UUID `json:"id"`
	}
	createdEntry := maintenanceJSONRequest(t, router, http.MethodPost, maintenancePath, session.Raw,
		`{"name":"Oil change","completedDate":"","scheduledDate":"2026-12-25","description":"","cost":"0"}`,
		http.StatusCreated)
	require.NoError(t, json.Unmarshal(createdEntry.Body.Bytes(), &entry))
	require.NotEqual(t, uuid.Nil, entry.ID)

	updatePath := "/api/v1/maintenance/" + entry.ID.String()
	maintenanceJSONRequest(t, router, http.MethodPut, updatePath, session.Raw,
		`{"name":"Oil change","completedDate":"","scheduledDate":"","description":"","cost":"0"}`,
		http.StatusUnprocessableEntity)
	maintenanceJSONRequest(t, router, http.MethodPut, updatePath, session.Raw,
		`{"name":"Oil change","completedDate":"2026-12-20","scheduledDate":"","description":"","cost":"0"}`,
		http.StatusOK)
}
