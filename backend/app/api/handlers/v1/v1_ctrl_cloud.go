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
	case ent.IsNotFound(err), errors.Is(err, repo.ErrCollectionUnavailable),
		errors.Is(err, repo.ErrInvitationExpired), errors.Is(err, repo.ErrInvitationUsedUp):
		return validate.NewRequestError(errors.New("member invitation is not available"), http.StatusForbidden)
	case errors.Is(err, services.ErrorPasswordTooShort), errors.Is(err, services.ErrHostedRegistrationName):
		return validate.NewRequestError(err, http.StatusBadRequest)
	default:
		return err
	}
}
