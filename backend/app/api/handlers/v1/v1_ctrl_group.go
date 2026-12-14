package v1

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/samber/lo"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

type (
	GroupInvitationCreate struct {
		Uses             *int      `json:"uses,omitempty"             validate:"omitempty,min=1,max=100"`
		ExpiresAt        time.Time `json:"expiresAt"`
		RecipientEmail   string    `json:"recipientEmail,omitempty"`
		RecipientIssuer  string    `json:"recipientIssuer,omitempty"`
		RecipientSubject string    `json:"recipientSubject,omitempty"`
		Role             string    `json:"role,omitempty"`
	}

	GroupInvitation struct {
		ID               uuid.UUID `json:"id"`
		Token            string    `json:"token"`
		ExpiresAt        time.Time `json:"expiresAt"`
		Uses             int       `json:"uses"`
		RecipientEmail   string    `json:"recipientEmail,omitempty"`
		RecipientIssuer  string    `json:"recipientIssuer,omitempty"`
		RecipientSubject string    `json:"recipientSubject,omitempty"`
		Role             string    `json:"role"`
	}

	GroupAcceptInvitationResponse struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}

	CreateRequest struct {
		Name string `json:"name" validate:"required"`
	}
)

// HandleGroupGet godoc
//
//	@Summary	Get Group
//	@Tags		Group
//	@Produce	json
//	@Success	200	{object}	repo.Group
//	@Router		/v1/groups [Get]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupGet() errchain.HandlerFunc {
	fn := func(r *http.Request) (repo.Group, error) {
		auth := services.NewContext(r.Context())
		return ctrl.repo.Groups.GroupByID(auth, auth.GID)
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupUpdate godoc
//
//	@Summary	Update Group
//	@Tags		Group
//	@Produce	json
//	@Param		payload	body		repo.GroupUpdate	true	"User Data"
//	@Success	200		{object}	repo.Group
//	@Router		/v1/groups [Put]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupUpdate() errchain.HandlerFunc {
	fn := func(r *http.Request, body repo.GroupUpdate) (repo.Group, error) {
		auth := services.NewContext(r.Context())

		ok := ctrl.svc.Currencies.IsSupported(body.Currency)
		if !ok {
			return repo.Group{}, validate.NewFieldErrors(
				validate.NewFieldError("currency", "currency '"+body.Currency+"' is not supported"),
			)
		}

		return ctrl.svc.Group.UpdateGroup(auth, body)
	}

	return adapters.Action(fn, http.StatusOK)
}

// HandleGroupInvitationsCreate godoc
//
//	@Summary	Create Group Invitation
//	@ID			groupInvitationCreate
//	@Tags		Group
//	@Produce	json
//	@Param		payload	body		GroupInvitationCreate	true	"User Data"
//	@Success	200		{object}	GroupInvitation
//	@Router		/v1/groups/invitations [Post]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupInvitationsCreate() errchain.HandlerFunc {
	fn := func(r *http.Request, body GroupInvitationCreate) (GroupInvitation, error) {
		auth := services.NewContext(r.Context())
		uses := 1
		if body.Uses != nil {
			uses = *body.Uses
			if uses < 1 || uses > 100 {
				return GroupInvitation{}, validate.NewRequestError(errors.New("uses must be between 1 and 100"), http.StatusBadRequest)
			}
		}
		addressed := body.RecipientEmail != "" || body.RecipientIssuer != "" || body.RecipientSubject != ""
		var (
			invitation repo.GroupInvitation
			token      string
			err        error
		)
		if ctrl.config.Cloud.Enabled && !addressed {
			// New hosted invitations must name a recipient. Invitations issued
			// before this rule remain usable through their original links.
			return GroupInvitation{}, hostedInvitationError(services.ErrInvitationRecipientRequired)
		}
		if ctrl.config.Cloud.Enabled {
			invitation, token, err = ctrl.svc.Group.NewAddressedInvitation(
				auth,
				body.ExpiresAt,
				body.RecipientEmail,
				body.RecipientIssuer,
				body.RecipientSubject,
				body.Role,
			)
		} else {
			if body.ExpiresAt.IsZero() {
				body.ExpiresAt = time.Now().Add(time.Hour * 24)
			}
			invitation, token, err = ctrl.svc.Group.NewInvitation(auth, uses, body.ExpiresAt)
		}
		if err != nil {
			if ctrl.config.Cloud.Enabled {
				return GroupInvitation{}, hostedInvitationError(err)
			}
			return GroupInvitation{}, err
		}

		return GroupInvitation{
			ID:               invitation.ID,
			Token:            token,
			ExpiresAt:        invitation.ExpiresAt,
			Uses:             invitation.Uses,
			RecipientEmail:   invitation.RecipientEmail,
			RecipientIssuer:  invitation.RecipientIssuer,
			RecipientSubject: invitation.RecipientSubject,
			Role:             invitation.Role,
		}, nil
	}

	return adapters.Action(fn, http.StatusCreated)
}

// HandleGroupsGetAll godoc
//
//	@Summary	Get All Groups
//	@Tags		Group
//	@Produce	json
//	@Success	200	{object}	[]repo.Group
//	@Router		/v1/groups/all [Get]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupsGetAll() errchain.HandlerFunc {
	fn := func(r *http.Request) ([]repo.Group, error) {
		return ctrl.svc.Group.GetAllGroups(services.NewContext(r.Context()))
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupCreate godoc
//
//	@Summary		Create Group
//	@Description	Self-hosted instances create autonomously. A hosted owner must have a fresh commercial owned-collections scope and a free collection place.
//	@Tags			Group
//	@Produce		json
//	@Param			payload	body		CreateRequest	true	"Create group request"
//	@Success		201		{object}	repo.Group
//	@Failure		403		{object}	validate.ErrorResponse	"A collection place or commercial scope is unavailable"
//	@Router			/v1/groups [Post]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupCreate() errchain.HandlerFunc {
	fn := func(r *http.Request, body CreateRequest) (repo.Group, error) {
		auth := services.NewContext(r.Context())
		if !ctrl.config.Cloud.Enabled {
			return ctrl.svc.Group.CreateGroup(auth, body.Name)
		}
		group, err := ctrl.svc.Group.CreateHostedCollection(auth, body.Name)
		switch {
		case isGrowthError(err):
			return repo.Group{}, mapGrowthError(err)
		case errors.Is(err, repo.ErrHostedIdentityRequired), errors.Is(err, repo.ErrAccountDeletionPending):
			return repo.Group{}, validate.NewRequestError(err, http.StatusForbidden)
		case errors.Is(err, services.ErrHostedRegistrationName):
			return repo.Group{}, validate.NewRequestError(err, http.StatusBadRequest)
		default:
			return group, err
		}
	}

	return adapters.Action(fn, http.StatusCreated)
}

// HandleGroupDelete godoc
//
//	@Summary	Delete Group
//	@Tags		Group
//	@Produce	json
//	@Success	204
//	@Router		/v1/groups [Delete]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupDelete() errchain.HandlerFunc {
	fn := func(r *http.Request) (any, error) {
		auth := services.NewContext(r.Context())

		// Get the current user to check their groups
		currentUser, err := ctrl.repo.Users.GetOneID(auth, auth.UID)
		if err != nil {
			return nil, err
		}

		// Safeguard: prevent deleting if this is the user's only group
		if len(currentUser.GroupIDs) <= 1 {
			return nil, validate.NewRequestError(errors.New("cannot delete the only group you are a member of"), http.StatusBadRequest)
		}

		// If the group being deleted is the user's default group, reassign to another group
		if currentUser.DefaultGroupID == auth.GID {
			// Find another group the user is a member of
			newDefaultGroupID, _ := lo.Find(currentUser.GroupIDs, func(gid uuid.UUID) bool {
				return gid != auth.GID
			})

			// Update the user's default group
			if err := ctrl.repo.Users.UpdateDefaultGroup(auth, auth.UID, newDefaultGroupID); err != nil {
				return nil, err
			}
		}

		err = ctrl.svc.Group.DeleteGroup(auth)
		return nil, err
	}

	return adapters.Command(fn, http.StatusNoContent)
}

// HandleGroupInvitationsGetAll godoc
//
//	@Summary	Get All Group Invitations
//	@Tags		Group
//	@Produce	json
//	@Success	200	{object}	[]repo.GroupInvitation
//	@Router		/v1/groups/invitations [Get]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupInvitationsGetAll() errchain.HandlerFunc {
	fn := func(r *http.Request) ([]repo.GroupInvitation, error) {
		auth := services.NewContext(r.Context())
		return ctrl.repo.Groups.InvitationGetAll(auth, auth.GID)
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupMembersGetAll godoc
//
//	@Summary	Get All Group Members
//	@Tags		Group
//	@Produce	json
//	@Success	200	{object}	[]repo.UserSummary
//	@Router		/v1/groups/members [Get]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupMembersGetAll() errchain.HandlerFunc {
	fn := func(r *http.Request) ([]repo.UserSummary, error) {
		auth := services.NewContext(r.Context())
		return ctrl.repo.Users.GetUsersByGroupID(auth, auth.GID)
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupMemberRemove godoc
//
//	@Summary	Remove User from Group
//	@Tags		Group
//	@Produce	json
//	@Param		user_id			path	string	true	"User ID"
//	@Param		Idempotency-Key	header	string	false	"Revocation operation UUID (required in hosted mode; reuse on retry)"
//	@Success	204
//	@Failure	400	{object}	map[string]string	"Invalid request or operation ID"
//	@Failure	403	{object}	map[string]string	"Collection owner required"
//	@Failure	404	{object}	map[string]string	"Membership not found"
//	@Failure	409	{object}	map[string]string	"Operation ID reused for different content, or a newer membership was granted"
//	@Failure	503	{object}	map[string]string	"Revocation unconfirmed; retry with the same operation ID"
//	@Router		/v1/groups/members/{user_id} [Delete]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupMemberRemove() errchain.HandlerFunc {
	fn := func(r *http.Request, userID uuid.UUID) (any, error) {
		auth := services.NewContext(r.Context())

		// Safeguard: prevent user from removing themselves
		if userID == auth.UID {
			return nil, validate.NewRequestError(errors.New("cannot remove yourself from the group"), http.StatusBadRequest)
		}

		if ctrl.svc.Group.HasMembershipJournal() {
			keys := r.Header.Values("Idempotency-Key")
			if len(keys) != 1 {
				return nil, validate.NewRequestError(errors.New("one Idempotency-Key UUID is required"), http.StatusBadRequest)
			}
			key, err := uuid.Parse(keys[0])
			if err != nil || key == uuid.Nil {
				return nil, validate.NewRequestError(errors.New("Idempotency-Key must be a UUID"), http.StatusBadRequest)
			}
			return nil, ctrl.svc.Group.RevokeMembership(auth, userID, key)
		}

		// Safeguard: prevent removing the last member
		members, err := ctrl.repo.Users.GetUsersByGroupID(auth, auth.GID)
		if err != nil {
			return nil, err
		}
		if len(members) <= 1 {
			return nil, validate.NewRequestError(errors.New("cannot remove the last member from the group"), http.StatusBadRequest)
		}

		err = ctrl.svc.Group.RemoveMember(auth, userID)
		return nil, err
	}

	return adapters.CommandID("user_id", fn, http.StatusNoContent)
}

// HandleGroupInvitationsDelete godoc
//
//	@Summary	Delete Group Invitation
//	@Tags		Group
//	@Produce	json
//	@Param		id	path	string	true	"Invitation ID"
//	@Success	204
//	@Router		/v1/groups/invitations/{id} [Delete]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupInvitationsDelete() errchain.HandlerFunc {
	fn := func(r *http.Request, id uuid.UUID) (any, error) {
		auth := services.NewContext(r.Context())
		err := ctrl.svc.Group.DeleteInvitation(auth, id)
		return nil, err
	}

	return adapters.CommandID("id", fn, http.StatusNoContent)
}

// HandleGroupInvitationsAccept godoc
//
//	@Summary	Accept Group Invitation
//	@ID			groupInvitationAccept
//	@Tags		Group
//	@Produce	json
//	@Param		id	path		string	true	"Invitation Token"
//	@Success	200	{object}	GroupAcceptInvitationResponse
//	@Failure	403	{object}	map[string]string	"invitation is not available or the owner guest limit is reached"
//	@Router		/v1/groups/invitations/{id} [Post]
//	@Security	Bearer
func (ctrl *V1Controller) HandleGroupInvitationsAccept() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupAcceptInvitationResponse, error) {
		token := chi.URLParam(r, "id")
		if token == "" {
			return GroupAcceptInvitationResponse{}, validate.NewRequestError(errors.New("token is required"), http.StatusBadRequest)
		}

		auth := services.NewContext(r.Context())
		group, err := ctrl.svc.Group.AcceptInvitation(auth, token, ctrl.config.Cloud.Enabled)
		if err != nil {
			oplog.Warn(r.Context(), oplog.EventHostedInvitation).Str("code", "accept_failed").
				Msg("addressed invitation was not accepted")
			if ctrl.config.Cloud.Enabled {
				return GroupAcceptInvitationResponse{}, hostedInvitationError(err)
			}
			if errors.Is(err, repo.ErrInvitationAlreadyMember) {
				return GroupAcceptInvitationResponse{}, validate.NewRequestError(err, http.StatusBadRequest)
			}
			return GroupAcceptInvitationResponse{}, err
		}
		oplog.Info(r.Context(), oplog.EventHostedInvitation).Str("code", "accepted").
			Msg("addressed invitation accepted")

		return GroupAcceptInvitationResponse{ID: group.ID, Name: group.Name}, nil
	}

	handler := adapters.Command(fn, http.StatusOK)
	return func(w http.ResponseWriter, r *http.Request) error {
		invitation, err := ctrl.repo.Groups.InvitationGet(r.Context(), hasher.HashToken(chi.URLParam(r, "id")))
		if err != nil {
			return hostedInvitationError(err)
		}
		// Verify the collection against the journal before acceptance, but
		// release the issuance fence before the acceptance writes its own
		// journaled use; acceptance rechecks the collection under its own
		// transaction and a fresh membership is a new grant.
		if err := ctrl.svc.Group.CheckVerifiedCollection(r.Context(), invitation.Group.ID); err != nil {
			return err
		}
		return mid.FlushCollectionResponse(w, handler(w, r))
	}
}

const cookieNameInvitationContinuation = "hb.invite.continuation"

// HandleGroupInvitationContinue godoc
//
//	@Summary		Open an addressed invitation
//	@Description	Creates a short-lived browser-bound continuation and sends
//	@Description	the recipient to the hosted cabinet registration entry point
//	@Description	or straight to the configured OIDC provider.
//	@Tags			Group
//	@ID				groupInvitationContinue
//	@Param			token	query	string	true	"Invitation Token"
//	@Success		302
//	@Failure		403	{object}	map[string]string	"invitation is not available"
//	@Router			/v1/groups/invitations/continue [Get]
func (ctrl *V1Controller) HandleGroupInvitationContinue() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		// The incoming URL carries the raw invitation credential. Never let a
		// redirect put it in a Referer header sent to the cabinet or provider.
		w.Header().Set("Referrer-Policy", "no-referrer")
		token := r.URL.Query().Get("token")
		if token == "" {
			return validate.NewRequestError(errors.New("invitation is not available"), http.StatusForbidden)
		}
		invitation, handle, expiresAt, err := ctrl.svc.Group.OpenInvitation(services.NewContext(r.Context()), token)
		if err != nil {
			return validate.NewRequestError(errors.New("invitation is not available"), http.StatusForbidden)
		}
		ctrl.setInvitationContinuationCookie(w, r, handle, expiresAt)

		if ctrl.oidcProvider == nil {
			// Self-hosted installations keep their local invitation page.
			http.Redirect(w, r, "/?token="+url.QueryEscape(token), http.StatusFound)
			return nil
		}
		if registrationURL := ctrl.oidcProvider.CabinetRegistrationURL(); registrationURL != "" {
			target, parseErr := url.Parse(registrationURL)
			if parseErr != nil {
				return parseErr
			}
			query := target.Query()
			query.Set("continuation", handle)
			target.RawQuery = query.Encode()
			http.Redirect(w, r, target.String(), http.StatusFound)
			return nil
		}
		_, err = ctrl.oidcProvider.InitiateOIDCFlowForInvitation(w, r, invitation.ID)
		return err
	}
}

// HandleGroupInvitationResume godoc
//
//	@Summary		Resume an addressed invitation after cabinet registration
//	@Description	Consumes the browser-bound continuation and starts the OIDC
//	@Description	transaction for the original invitation.
//	@Tags			Group
//	@ID				groupInvitationResume
//	@Param			continuation	query	string	true	"Continuation handle"
//	@Success		302
//	@Failure		403	{object}	map[string]string	"continuation is not valid"
//	@Router			/v1/groups/invitations/resume [Get]
func (ctrl *V1Controller) HandleGroupInvitationResume() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		// The continuation handle must not reach the provider in a Referer.
		w.Header().Set("Referrer-Policy", "no-referrer")
		if ctrl.oidcProvider == nil || !ctrl.oidcProvider.ResumeURLMatches(r) {
			return validate.NewRequestError(errors.New("invitation continuation is not valid"), http.StatusForbidden)
		}
		handle := r.URL.Query().Get("continuation")
		cookie, err := r.Cookie(cookieNameInvitationContinuation)
		if err != nil || handle == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(handle)) != 1 {
			return validate.NewRequestError(errors.New("invitation continuation is not valid"), http.StatusForbidden)
		}
		invitationID, err := ctrl.svc.Group.ConsumeInvitationContinuation(services.NewContext(r.Context()), handle)
		if err != nil {
			return validate.NewRequestError(errors.New("invitation continuation is not valid"), http.StatusForbidden)
		}
		ctrl.clearInvitationContinuationCookie(w, r)
		_, err = ctrl.oidcProvider.InitiateOIDCFlowForInvitation(w, r, invitationID)
		return err
	}
}

// HandleGroupInvitationConfirmPreparation godoc
//
//	@Summary		Confirm an owner preparation
//	@Description	Explicitly claims a collection an operator prepared for the
//	@Description	authenticated session's hosted identity. Opening the link or
//	@Description	signing in does not call this endpoint.
//	@Tags			Group
//	@ID				groupInvitationConfirmPreparation
//	@Param			id	path		string	true	"Invitation ID"
//	@Success		200	{object}	GroupAcceptInvitationResponse
//	@Failure		400	{object}	map[string]string	"invalid invitation ID"
//	@Failure		401	{object}	map[string]string	"authentication required or session revoked"
//	@Failure		403	{object}	map[string]string	"preparation is not available"
//	@Router			/v1/groups/invitations/{id}/confirm [Post]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupInvitationConfirmPreparation() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupAcceptInvitationResponse, error) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil || id == uuid.Nil {
			return GroupAcceptInvitationResponse{}, validate.NewRequestError(errors.New("valid invitation ID required"), http.StatusBadRequest)
		}
		auth := services.NewContext(r.Context())
		group, err := ctrl.svc.Group.ConfirmPreparation(auth, id)
		if err != nil {
			oplog.Warn(r.Context(), oplog.EventHostedInvitation).Str("code", "preparation_confirmation_failed").
				Msg("owner preparation was not confirmed")
			return GroupAcceptInvitationResponse{}, hostedInvitationError(err)
		}
		oplog.Info(r.Context(), oplog.EventHostedInvitation).Str("code", "preparation_confirmed").
			Msg("owner preparation confirmed")
		return GroupAcceptInvitationResponse{ID: group.ID, Name: group.Name}, nil
	}
	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupInvitationAcceptBound godoc
//
//	@Summary		Accept a bound addressed invitation
//	@Description	Consumes the invitation whose fresh OIDC claims are bound to
//	@Description	the current hosted session.
//	@Tags			Group
//	@ID				groupInvitationAcceptBound
//	@Param			id	path		string	true	"Invitation ID"
//	@Success		200	{object}	GroupAcceptInvitationResponse
//	@Failure		400	{object}	map[string]string	"invalid invitation ID"
//	@Failure		401	{object}	map[string]string	"hosted session is no longer authorized"
//	@Failure		403	{object}	map[string]string	"invitation is not available or the owner guest limit is reached"
//	@Router			/v1/groups/invitations/{id}/accept [Post]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupInvitationAcceptBound() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupAcceptInvitationResponse, error) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil || id == uuid.Nil {
			return GroupAcceptInvitationResponse{}, validate.NewRequestError(errors.New("valid invitation ID required"), http.StatusBadRequest)
		}
		auth := services.NewContext(r.Context())
		group, err := ctrl.svc.Group.AcceptBoundInvitation(auth, id)
		if err != nil {
			oplog.Warn(r.Context(), oplog.EventHostedInvitation).Str("code", "bound_accept_failed").
				Msg("bound invitation was not accepted")
			return GroupAcceptInvitationResponse{}, hostedInvitationError(err)
		}
		oplog.Info(r.Context(), oplog.EventHostedInvitation).Str("code", "bound_accepted").
			Msg("bound invitation accepted")
		return GroupAcceptInvitationResponse{ID: group.ID, Name: group.Name}, nil
	}
	return adapters.Command(fn, http.StatusOK)
}

func (ctrl *V1Controller) setInvitationContinuationCookie(w http.ResponseWriter, r *http.Request, handle string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieNameInvitationContinuation,
		Value:    handle,
		Expires:  expires,
		Domain:   noPort(r.Host),
		Secure:   ctrl.cookieSecure,
		HttpOnly: true,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})
}

func (ctrl *V1Controller) clearInvitationContinuationCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieNameInvitationContinuation,
		Value:    "",
		Expires:  time.Unix(0, 0),
		Domain:   noPort(r.Host),
		MaxAge:   -1,
		Secure:   ctrl.cookieSecure,
		HttpOnly: true,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})
}
