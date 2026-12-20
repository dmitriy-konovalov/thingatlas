package main

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const (
	personalDataConsentRequiredCode    = "personal_data_consent_required"
	personalDataConsentUnavailableCode = "personal_data_consent_unavailable"

	// personalDataConsentURLHeader carries the cabinet screen the interface
	// opens. The refusal itself keeps the ordinary API error envelope.
	personalDataConsentURLHeader = "X-ThingAtlas-Consent-URL"
)

// personalDataConsentExempt lists authenticated routes that must stay open
// while the gate is closed: ending a session and renewing it. The document,
// support and personal-data request exits live in the cabinet, not here.
func personalDataConsentExempt(r *http.Request) bool {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/users/logout":
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/users/logout/all":
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/refresh":
		return true
	}
	// A hosted user must always be able to revoke a known App key by ID even
	// while repeat personal-data consent is required. Issuance and working
	// App-key routes keep the ordinary consent checks.
	if r.Method == http.MethodDelete {
		if rawID, ok := strings.CutPrefix(r.URL.Path, "/api/v1/users/self/app-keys/"); ok &&
			rawID != "" && !strings.Contains(rawID, "/") {
			id, err := uuid.Parse(rawID)
			return err == nil && id != uuid.Nil
		}
	}
	return false
}

// personalDataConsentGate checks the cabinet for a hosted identity. It returns
// a refusal while work must stay closed. Local accounts and self-hosted
// deployments have no hosted identity key and are never gated.
func (a *app) personalDataConsentGate(w http.ResponseWriter, r *http.Request, user repo.UserOut) error {
	if a.services.PersonalDataConsent == nil || personalDataConsentExempt(r) {
		return nil
	}
	if user.OidcIssuer == nil || user.OidcSubject == nil {
		return nil
	}
	if *user.OidcIssuer == "" || *user.OidcSubject == "" {
		return nil
	}

	status, err := a.services.PersonalDataConsent.Status(r.Context(), *user.OidcIssuer, *user.OidcSubject)
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedConsent).
			Str("code", "unavailable").
			Msg("personal-data consent status unavailable; keeping hosted work closed")
		status := http.StatusForbidden
		if services.IsMCPChannel(r.Context()) {
			status = http.StatusServiceUnavailable
		}
		return a.personalDataConsentRefusal(w, status, personalDataConsentUnavailableCode,
			"personal-data consent status is unavailable")
	}
	if status.Restricted {
		oplog.Info(r.Context(), oplog.EventHostedConsent).
			Str("code", "required").
			Int64("revision", status.Revision).
			Msg("hosted work closed until personal-data consent is repeated")
		return a.personalDataConsentRefusal(w, http.StatusForbidden, personalDataConsentRequiredCode,
			"repeat personal-data consent is required")
	}
	oplog.Debug(r.Context(), oplog.EventHostedConsent).Str("code", "allowed").Msg("personal-data consent satisfied")
	return nil
}

// personalDataConsentRefusal answers a working API call with the ordinary
// error envelope, a stable machine code and the cabinet screen. The session is
// left intact, so the same session resumes working after an explicit grant.
func (a *app) personalDataConsentRefusal(w http.ResponseWriter, status int, code, message string) error {
	w.Header().Set(personalDataConsentURLHeader, a.conf.Cloud.PersonalDataConsentURL)
	return validate.NewRequestErrorCode(errors.New(message), status, code)
}
