package v1

import (
	"errors"
	"net/http"
	"strings"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

type HostedOwnerInvitationRequest struct {
	Token string `json:"token" validate:"required,max=64"`
}

// HandleHostedOwnerInvitation godoc
//
//	@Summary	Confirm a hosted collection owner invitation
//	@Tags		Group
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		HostedOwnerInvitationRequest	true	"Owner invitation"
//	@Success	200		{object}	GroupAcceptInvitationResponse
//	@Failure	403		{object}	map[string]string
//	@Router		/v1/groups/owner-invitations/accept [post]
//	@Security	Bearer
func (ctrl *V1Controller) HandleHostedOwnerInvitation() errchain.HandlerFunc {
	return adapters.Action(func(r *http.Request, body HostedOwnerInvitationRequest) (GroupAcceptInvitationResponse, error) {
		if !strings.HasPrefix(body.Token, services.OwnerInvitationPrefix) {
			return GroupAcceptInvitationResponse{}, hostedInvitationError(repo.ErrOwnerInvitation)
		}
		auth := services.NewContext(r.Context())
		group, err := ctrl.repo.Groups.ConfirmHostedOwner(auth, body.Token, auth.UID, nil)
		if err != nil {
			return GroupAcceptInvitationResponse{}, hostedInvitationError(err)
		}
		return GroupAcceptInvitationResponse{ID: group.ID, Name: group.Name}, nil
	}, http.StatusOK)
}

func hostedInvitationError(err error) error {
	switch {
	case errors.Is(err, repo.ErrOwnerInvitation):
		return validate.NewRequestError(err, http.StatusForbidden)
	case errors.Is(err, repo.ErrOwnerAccountExists):
		return validate.NewRequestError(err, http.StatusConflict)
	case ent.IsNotFound(err), errors.Is(err, repo.ErrCollectionUnavailable):
		return validate.NewRequestError(errors.New("member invitation is not available"), http.StatusForbidden)
	case errors.Is(err, services.ErrorPasswordTooShort), errors.Is(err, services.ErrHostedRegistrationName):
		return validate.NewRequestError(err, http.StatusBadRequest)
	default:
		return err
	}
}
