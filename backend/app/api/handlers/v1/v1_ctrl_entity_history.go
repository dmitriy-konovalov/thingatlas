package v1

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
	"go.opentelemetry.io/otel/attribute"
)

type entityHistoryQueryParams struct {
	Kind   string `schema:"kind"`
	Limit  string `schema:"limit"`
	Cursor string `schema:"cursor"`
}

// HandleEntityHistory godoc
//
//	@Summary	Get Entity History
//	@Tags		Entities
//	@Produce	json
//	@Param		id		path		string	true	"Entity ID"
//	@Param		kind	query		string	false	"history filter: all, movement or change (default all)"	Enums(all, movement, change)
//	@Param		limit	query		int		false	"maximum number of events (default 50, max 200)"
//	@Param		cursor	query		string	false	"opaque cursor returned as nextCursor by the previous page"
//	@Success	200		{object}	repo.EntityHistoryPage
//	@Failure	404		{object}	validate.ErrorResponse	"Entity not found"
//	@Failure	422		{object}	validate.ErrorResponse	"Validation Error"
//	@Router		/v1/entities/{id}/history [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleEntityHistory() errchain.HandlerFunc {
	fn := func(r *http.Request, ID uuid.UUID, params entityHistoryQueryParams) (repo.EntityHistoryPage, error) {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleEntityHistory",
			attribute.String("entity.id", ID.String()))
		defer span.End()

		query, err := parseEntityHistoryQuery(params)
		if err != nil {
			recordCtrlSpanError(span, err)
			return repo.EntityHistoryPage{}, err
		}

		auth := services.NewContext(spanCtx)
		span.SetAttributes(attribute.String("group.id", auth.GID.String()))
		page, err := ctrl.repo.Entities.ListEntityHistory(auth, auth.GID, ID, query)
		if err != nil {
			err = mapEntityHistoryError(err)
			recordCtrlSpanError(span, err)
			return page, err
		}
		span.SetAttributes(attribute.Int("history.items.count", len(page.Items)))
		return page, nil
	}

	return adapters.QueryID("id", fn, http.StatusOK)
}

func entityHistoryLimitMessage() string {
	return fmt.Sprintf("must be an integer between 1 and %d", repo.EntityHistoryMaxLimit)
}

func parseEntityHistoryQuery(params entityHistoryQueryParams) (repo.EntityHistoryQuery, error) {
	kind := strings.TrimSpace(params.Kind)
	if kind == "" {
		kind = string(repo.EntityHistoryFilterAll)
	}
	query := repo.EntityHistoryQuery{
		Filter: repo.EntityHistoryFilter(kind),
		Limit:  repo.EntityHistoryDefaultLimit,
		Cursor: params.Cursor,
	}
	if raw := strings.TrimSpace(params.Limit); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > repo.EntityHistoryMaxLimit {
			return repo.EntityHistoryQuery{}, validate.NewFieldErrors(
				validate.NewFieldError("limit", entityHistoryLimitMessage()))
		}
		query.Limit = limit
	}
	return query, nil
}

func mapEntityHistoryError(err error) error {
	switch {
	case errors.Is(err, repo.ErrInvalidEntityHistoryFilter):
		return validate.NewFieldErrors(validate.NewFieldError("kind", "must be one of all, movement, change"))
	case errors.Is(err, repo.ErrInvalidEntityHistoryLimit):
		return validate.NewFieldErrors(validate.NewFieldError("limit", entityHistoryLimitMessage()))
	case errors.Is(err, repo.ErrInvalidEntityHistoryCursor):
		return validate.NewFieldErrors(validate.NewFieldError("cursor", "invalid cursor"))
	default:
		return err
	}
}
