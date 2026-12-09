package v1

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

// GroupClosureResponse reports the owner-visible closure state of a collection.
// The owner may export during an open window and cancel before it ends or
// before early deletion is confirmed.
type GroupClosureResponse struct {
	CollectionID uuid.UUID          `json:"collectionId"`
	Closure      *repo.GroupClosure `json:"closure"`
}

// HandleGroupClosureOpen godoc
//
//	@Summary		Close Owned Collection
//	@Description	The owner closes their own hosted collection. Ordinary access stops immediately and the owner may export for thirty calendar days. Repeating the request while the closure is open keeps the original deadline.
//	@Tags			Group
//	@Produce		json
//	@Success		200	{object}	GroupClosureResponse
//	@Failure		403	{object}	validate.ErrorResponse	"Only the collection owner can close it"
//	@Failure		409	{object}	validate.ErrorResponse	"The export window already ended or final deletion is in progress"
//	@Failure		404	{object}	validate.ErrorResponse	"The collection is not a hosted collection"
//	@Router			/v1/groups/closure [Post]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupClosureOpen() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupClosureResponse, error) {
		auth := services.NewContext(r.Context())
		closure, err := ctrl.svc.Group.CloseOwnedCollection(auth)
		if err != nil {
			return GroupClosureResponse{}, groupClosureError(err)
		}
		return GroupClosureResponse{CollectionID: auth.GID, Closure: closure}, nil
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupClosureCancel godoc
//
//	@Summary		Cancel Owned Collection Closure
//	@Description	The owner withdraws their own collection closure while the export window is open and early deletion has not been confirmed. Ordinary access returns when the owner's current rights allow it.
//	@Tags			Group
//	@Produce		json
//	@Success		200	{object}	GroupClosureResponse
//	@Failure		403	{object}	validate.ErrorResponse	"Only the collection owner can cancel closure"
//	@Failure		409	{object}	validate.ErrorResponse	"The export window already ended or final deletion is in progress"
//	@Failure		404	{object}	validate.ErrorResponse	"The collection is not a hosted collection"
//	@Router			/v1/groups/closure [Delete]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupClosureCancel() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupClosureResponse, error) {
		auth := services.NewContext(r.Context())
		closure, err := ctrl.svc.Group.CancelOwnedCollectionClosure(auth)
		if err != nil {
			return GroupClosureResponse{}, groupClosureError(err)
		}
		return GroupClosureResponse{CollectionID: auth.GID, Closure: closure}, nil
	}

	return adapters.Command(fn, http.StatusOK)
}

func groupClosureError(err error) error {
	switch {
	case errors.Is(err, repo.ErrClosureWindowEnded),
		errors.Is(err, repo.ErrClosureConflict),
		errors.Is(err, repo.ErrCollectionDeletionNotEligible):
		return validate.NewRequestError(err, http.StatusConflict)
	case ent.IsNotFound(err):
		return validate.NewRequestError(err, http.StatusNotFound)
	default:
		return err
	}
}
