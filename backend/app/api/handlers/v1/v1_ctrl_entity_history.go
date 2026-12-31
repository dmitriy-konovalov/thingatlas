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
	fn := func(r *http.Request, ID uuid.UUID) (repo.EntityHistoryPage, error) {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleEntityHistory",
			attribute.String("entity.id", ID.String()))
		defer span.End()

		query, err := parseEntityHistoryQuery(r)
		if err != nil {
			recordCtrlSpanError(span, err)
			return repo.EntityHistoryPage{}, err
		}

		auth := services.NewContext(spanCtx)
		span.SetAttributes(attribute.String("group.id", auth.GID.String()))
		page, err := ctrl.repo.Entities.ListEntityHistory(auth, auth.GID, ID, query)
		if err != nil {
			switch {
			case errors.Is(err, repo.ErrInvalidEntityHistoryFilter):
				err = validate.NewFieldErrors(validate.NewFieldError("kind", "must be one of all, movement, change"))
			case errors.Is(err, repo.ErrInvalidEntityHistoryLimit):
				err = validate.NewFieldErrors(validate.NewFieldError("limit", fmt.Sprintf("must be between 1 and %d", repo.EntityHistoryMaxLimit)))
			case errors.Is(err, repo.ErrInvalidEntityHistoryCursor):
				err = validate.NewFieldErrors(validate.NewFieldError("cursor", "invalid cursor"))
			}
			recordCtrlSpanError(span, err)
			return page, err
		}
		span.SetAttributes(attribute.Int("history.items.count", len(page.Items)))
		return page, nil
	}

	return adapters.CommandID("id", fn, http.StatusOK)
}

func parseEntityHistoryQuery(r *http.Request) (repo.EntityHistoryQuery, error) {
	params := r.URL.Query()
	query := repo.EntityHistoryQuery{
		Filter: repo.EntityHistoryFilterAll,
		Limit:  repo.EntityHistoryDefaultLimit,
		Cursor: params.Get("cursor"),
	}

	var errs validate.FieldErrors
	kind := strings.TrimSpace(params.Get("kind"))
	if kind == "" {
		kind = string(repo.EntityHistoryFilterAll)
	}
	switch repo.EntityHistoryFilter(kind) {
	case repo.EntityHistoryFilterAll, repo.EntityHistoryFilterMovement, repo.EntityHistoryFilterChange:
		query.Filter = repo.EntityHistoryFilter(kind)
	default:
		errs = append(errs, validate.NewFieldError("kind", "must be one of all, movement, change"))
	}

	if raw := strings.TrimSpace(params.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > repo.EntityHistoryMaxLimit {
			errs = append(errs, validate.NewFieldError("limit",
				fmt.Sprintf("must be an integer between 1 and %d", repo.EntityHistoryMaxLimit)))
		} else {
			query.Limit = limit
		}
	}
	if len(errs) > 0 {
		return repo.EntityHistoryQuery{}, errs
	}
	return query, nil
}
