package repo

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

type historyActorContextKey struct{}
type historySuppressedContextKey struct{}

const (
	defaultSystemHistoryActorName = "System"
	defaultUserHistoryActorName   = "User"
)

// WithHistoryActor attaches the author and source snapshot used by repository
// operations that write entity history in this context.
func WithHistoryActor(ctx context.Context, actor HistoryActor) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, historyActorContextKey{}, normalizeHistoryActor(actor))
}

// WithEntityHistorySuppressed disables history recording for internal
// follow-up writes that are part of a larger operation, such as CSV parent-ref
// resolution. The surrounding operation records its own event.
func WithEntityHistorySuppressed(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, historySuppressedContextKey{}, true)
}

func entityHistorySuppressed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	suppressed, _ := ctx.Value(historySuppressedContextKey{}).(bool)
	return suppressed
}

// HistoryActorFromContext returns the history actor attached to ctx, or the
// system actor when no actor was supplied.
func HistoryActorFromContext(ctx context.Context) HistoryActor {
	if ctx != nil {
		if actor, ok := ctx.Value(historyActorContextKey{}).(HistoryActor); ok {
			return normalizeHistoryActor(actor)
		}
	}
	return HistoryActor{
		Name:   defaultSystemHistoryActorName,
		Kind:   HistoryActorSystem,
		Source: HistorySourceSystem,
	}
}

// NewUserHistoryActor builds a user actor with the same name fallback used by
// request contexts: display name, then email, then user ID.
func NewUserHistoryActor(userID uuid.UUID, name, email string, appKeyID uuid.UUID, source HistorySource) HistoryActor {
	actorName := strings.TrimSpace(name)
	if actorName == "" {
		actorName = strings.TrimSpace(email)
	}
	if actorName == "" {
		actorName = userID.String()
	}
	actor := HistoryActor{
		Name:   actorName,
		Kind:   HistoryActorUser,
		Source: source,
	}
	if userID != uuid.Nil {
		id := userID
		actor.UserID = &id
	}
	if appKeyID != uuid.Nil {
		id := appKeyID
		actor.AppKeyID = &id
	}
	return actor
}

func normalizeHistoryActor(actor HistoryActor) HistoryActor {
	actor.Source = NormalizeHistorySource(actor.Source)
	if actor.Kind != HistoryActorUser && actor.Kind != HistoryActorSystem {
		if actor.UserID != nil && *actor.UserID != uuid.Nil {
			actor.Kind = HistoryActorUser
		} else {
			actor.Kind = HistoryActorSystem
		}
	}
	if actor.Kind == HistoryActorSystem {
		actor.UserID = nil
		actor.AppKeyID = nil
		if strings.TrimSpace(actor.Name) == "" {
			actor.Name = defaultSystemHistoryActorName
		}
		if actor.Source == "" {
			actor.Source = HistorySourceSystem
		}
		return actor
	}
	if actor.UserID != nil && *actor.UserID == uuid.Nil {
		actor.UserID = nil
	}
	if actor.AppKeyID != nil && *actor.AppKeyID == uuid.Nil {
		actor.AppKeyID = nil
	}
	if strings.TrimSpace(actor.Name) == "" {
		actor.Name = defaultUserHistoryActorName
	}
	if actor.Source == "" {
		actor.Source = HistorySourceWeb
	}
	return actor
}
