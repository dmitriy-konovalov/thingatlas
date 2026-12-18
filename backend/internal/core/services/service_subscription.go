package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

var (
	// ErrSubscriptionNotFound reports that the exact hosted identity has no
	// assigned plan. It is distinct from an unavailable billing dependency.
	ErrSubscriptionNotFound = errors.New("subscription not found")
	// ErrSubscriptionUnavailable reports that billing could not provide a
	// valid, current subscription projection.
	ErrSubscriptionUnavailable = errors.New("subscription unavailable")
)

// SubscriptionLimits is the plan revision's limit projection as returned by
// billing. Guests is nil when the plan leaves the guest allowance unlimited.
type SubscriptionLimits struct {
	Items           int64  `json:"items"`
	AttachmentBytes int64  `json:"attachmentBytes"`
	CollectionSlots int64  `json:"collectionSlots"`
	Guests          *int64 `json:"guests"          extensions:"x-nullable"`
}

type SubscriptionPlan struct {
	PlanID        uuid.UUID          `json:"planId"`
	PlanVersionID uuid.UUID          `json:"planVersionId"`
	Revision      int64              `json:"revision"`
	Name          string             `json:"name"`
	Description   string             `json:"description"`
	PriceKopecks  int64              `json:"priceKopecks"`
	Limits        SubscriptionLimits `json:"limits"`
	Trial         bool               `json:"trial"`
}

// SubscriptionOut is the whole owner-facing subscription projection. It never
// includes payments, receipts, history, future purchases or another client's
// data, and its period end comes from billing rather than a rights snapshot.
type SubscriptionOut struct {
	Plan                SubscriptionPlan `json:"plan"`
	State               string           `json:"state"               enums:"active,paused,cancelled"`
	CurrentPeriodEndsAt time.Time        `json:"currentPeriodEndsAt"`
}

// SubscriptionSettings configures the trusted read-only current-subscription
// call to billing. InstanceID is the core's configured hosted instance UUID.
type SubscriptionSettings struct {
	URL        string
	Token      string
	InstanceID string
	Timeout    time.Duration
	Client     *http.Client
}

type SubscriptionService struct {
	settings SubscriptionSettings
	client   *http.Client
}

func NewSubscriptionService(settings SubscriptionSettings) *SubscriptionService {
	if settings.Timeout <= 0 {
		settings.Timeout = 5 * time.Second
	}
	client := settings.Client
	if client == nil {
		client = &http.Client{Timeout: settings.Timeout}
	}
	return &SubscriptionService{settings: settings, client: client}
}

func (s *SubscriptionService) Current(ctx context.Context, issuer, subject string) (SubscriptionOut, error) {
	if s == nil || s.settings.URL == "" || s.settings.Token == "" || s.settings.InstanceID == "" {
		return SubscriptionOut{}, ErrSubscriptionUnavailable
	}
	if issuer == "" || subject == "" {
		return SubscriptionOut{}, ErrSubscriptionUnavailable
	}
	request, err := s.currentRequest(ctx, issuer, subject)
	if err != nil {
		return SubscriptionOut{}, err
	}
	response, err := s.client.Do(request)
	if err != nil {
		return SubscriptionOut{}, fmt.Errorf("%w: %w", ErrSubscriptionUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode == http.StatusNotFound {
		return SubscriptionOut{}, subscriptionNotFoundError(response)
	}
	if response.StatusCode != http.StatusOK {
		return SubscriptionOut{}, fmt.Errorf("%w: HTTP %d", ErrSubscriptionUnavailable, response.StatusCode)
	}
	return decodeSubscriptionResponse(io.LimitReader(response.Body, 256<<10), s.settings.InstanceID)
}

func (s *SubscriptionService) currentRequest(ctx context.Context, issuer, subject string) (*http.Request, error) {
	body, err := json.Marshal(map[string]string{"iss": issuer, "sub": subject})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSubscriptionUnavailable, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.settings.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSubscriptionUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-store")
	request.Header.Set("Authorization", "Bearer "+s.settings.Token)
	if id := oplog.RequestID(ctx); id != "" {
		request.Header.Set(oplog.RequestIDHeader, id)
	}
	return request, nil
}

func subscriptionNotFoundError(response *http.Response) error {
	var payload struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&payload)
	if payload.Error == "subscription_not_found" {
		return ErrSubscriptionNotFound
	}
	return fmt.Errorf("%w: HTTP %d", ErrSubscriptionUnavailable, response.StatusCode)
}

type subscriptionResponse struct {
	InstanceID          string            `json:"instanceId"`
	Plan                *SubscriptionPlan `json:"plan"`
	State               string            `json:"state"`
	CurrentPeriodEndsAt string            `json:"currentPeriodEndsAt"`
}

func decodeSubscriptionResponse(reader io.Reader, instanceID string) (SubscriptionOut, error) {
	invalid := fmt.Errorf("%w: invalid response", ErrSubscriptionUnavailable)
	var payload subscriptionResponse
	decoder := json.NewDecoder(reader)
	if err := decoder.Decode(&payload); err != nil {
		return SubscriptionOut{}, invalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return SubscriptionOut{}, invalid
	}
	if payload.InstanceID != instanceID || payload.Plan == nil {
		return SubscriptionOut{}, invalid
	}
	if payload.Plan.PlanID == uuid.Nil || payload.Plan.PlanVersionID == uuid.Nil ||
		payload.Plan.Revision < 1 || payload.Plan.Name == "" ||
		payload.Plan.PriceKopecks < 0 || payload.Plan.Limits.Items < 0 ||
		payload.Plan.Limits.AttachmentBytes < 0 || payload.Plan.Limits.CollectionSlots < 0 {
		return SubscriptionOut{}, invalid
	}
	if payload.Plan.Limits.Guests != nil && *payload.Plan.Limits.Guests < 0 {
		return SubscriptionOut{}, invalid
	}
	switch payload.State {
	case "active", "paused", "cancelled":
	default:
		return SubscriptionOut{}, invalid
	}
	periodEnd, err := time.Parse(time.RFC3339Nano, payload.CurrentPeriodEndsAt)
	if err != nil || periodEnd.IsZero() {
		return SubscriptionOut{}, invalid
	}
	return SubscriptionOut{
		Plan:                *payload.Plan,
		State:               payload.State,
		CurrentPeriodEndsAt: periodEnd.UTC(),
	}, nil
}
