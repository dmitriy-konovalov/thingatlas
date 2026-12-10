package v1

import (
	"errors"
	"net/http"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// hostedInvitationError maps member invitation failures to the public
// registration response without disclosing collection or recipient details.
func hostedInvitationError(err error) error {
	switch {
	case errors.Is(err, repo.ErrMemberAccountExists):
		return validate.NewRequestError(err, http.StatusConflict)
	case errors.Is(err, repo.ErrInvitationAlreadyMember):
		return validate.NewRequestError(err, http.StatusBadRequest)
	case errors.Is(err, repo.ErrPreparationConfirmation):
		return validate.NewRequestError(errors.New("preparation confirmation is required"), http.StatusForbidden)
	case errors.Is(err, repo.ErrAccountDeletionPending):
		return validate.NewRequestError(err, http.StatusForbidden)
	case errors.Is(err, repo.ErrCommercialLimitExceeded):
		// An exhausted owner guest allowance keeps its stable code so the
		// recipient sees the localized reason instead of a generic refusal.
		return mapGrowthError(err)
	case ent.IsNotFound(err), errors.Is(err, repo.ErrCollectionUnavailable),
		errors.Is(err, repo.ErrInvitationExpired), errors.Is(err, repo.ErrInvitationUsedUp),
		errors.Is(err, repo.ErrInvitationRevoked), errors.Is(err, repo.ErrInvitationRecipientMismatch),
		errors.Is(err, repo.ErrInvitationFreshEmailRequired), errors.Is(err, repo.ErrInvitationContinuation), errors.Is(err, repo.ErrInvitationBinding),
		errors.Is(err, repo.ErrInvitationBindingConsumed), errors.Is(err, services.ErrHostedInvitationOnly):
		return validate.NewRequestError(errors.New("member invitation is not available"), http.StatusForbidden)
	case errors.Is(err, services.ErrInvitationRecipientRequired), errors.Is(err, services.ErrInvitationRecipientInvalid),
		errors.Is(err, services.ErrInvitationExpiryInvalid), errors.Is(err, services.ErrInvitationRoleInvalid):
		return validate.NewRequestError(err, http.StatusBadRequest)
	case errors.Is(err, services.ErrHostedSessionRevoked), errors.Is(err, services.ErrHostedSessionUnverified):
		return validate.NewRequestError(errors.New("hosted session is no longer authorized"), http.StatusUnauthorized)
	case errors.Is(err, services.ErrorPasswordTooShort), errors.Is(err, services.ErrHostedRegistrationName):
		return validate.NewRequestError(err, http.StatusBadRequest)
	default:
		return err
	}
}
