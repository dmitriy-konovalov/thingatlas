package v1

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

// GroupDeletionConfirmation is the owner's explicit early-deletion decision.
// It ends ordinary access and export immediately; the background cleanup
// finalizes the collection within 24 hours.
type GroupDeletionConfirmation struct {
	CollectionID uuid.UUID `json:"collectionId"`
	ConfirmedAt  time.Time `json:"confirmedAt"`
	Status       string    `json:"status"`
}

// HandleGroupDeletionConfirmation godoc
//
//	@Summary		Confirm Early Collection Deletion
//	@Description	The owner gives up the rest of the export window. Access and ready archives close immediately; the background cleanup finalizes the deletion.
//	@Tags			Group
//	@Produce		json
//	@Success		200	{object}	GroupDeletionConfirmation
//	@Failure		409	{object}	validate.ErrorResponse	"The collection has no active export window or the window already ended"
//	@Router			/v1/groups/deletion-confirmation [Post]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupDeletionConfirmation() errchain.HandlerFunc {
	fn := func(r *http.Request) (GroupDeletionConfirmation, error) {
		auth := services.NewContext(r.Context())
		deletion, err := ctrl.svc.Group.ConfirmEarlyCollectionDeletion(auth)
		if errors.Is(err, repo.ErrCollectionDeletionNotEligible) {
			return GroupDeletionConfirmation{}, validate.NewRequestError(err, http.StatusConflict)
		}
		if err != nil {
			return GroupDeletionConfirmation{}, err
		}
		return GroupDeletionConfirmation{
			CollectionID: deletion.CollectionID,
			ConfirmedAt:  deletion.ConfirmedAt,
			Status:       deletion.Status,
		}, nil
	}

	return adapters.Command(fn, http.StatusOK)
}
