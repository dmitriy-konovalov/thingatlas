package services

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type contextKeys struct {
	name string
}

var (
	ContextUser          = &contextKeys{name: "User"}
	ContextUserToken     = &contextKeys{name: "UserToken"}
	ContextTenant        = &contextKeys{name: "Tenant"}
	ContextAPIKey        = &contextKeys{name: "APIKey"}
	ContextAppKey        = &contextKeys{name: "AppKey"}
	ContextHostedSession = &contextKeys{name: "HostedSession"}
	ContextMCPChannel    = &contextKeys{name: "MCPChannel"}
)

// AppKeyAuth is the authenticated hosted App-key identity placed in the
// request context. Permissions are the immutable collection map fixed at
// issuance; account, membership and collection checks run per request.
type AppKeyAuth struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	Issuer      string
	Subject     string
	Permissions map[uuid.UUID]repo.AppKeyAccess
}

type Context struct {
	context.Context

	// UID is a unique identifier for the acting user.
	UID uuid.UUID

	// GID is a unique identifier for the acting users group.
	GID uuid.UUID

	// User is the acting user.
	User *repo.UserOut

	// HostedSessionID identifies the hosted session bound to the request
	// token. It is uuid.Nil for local/self-hosted sessions and API keys.
	HostedSessionID uuid.UUID

	// AppKeyID identifies the hosted App key authenticated by the request, or
	// uuid.Nil when the request does not use an App key.
	AppKeyID uuid.UUID
}

// NewContext is a helper function that returns the service context from the context.
// This extracts the users from the context and embeds it into the ServiceContext struct
func NewContext(ctx context.Context) Context {
	user := UseUserCtx(ctx)
	gid := UseTenantCtx(ctx)

	var uid uuid.UUID
	if user != nil {
		uid = user.ID
		if gid == uuid.Nil {
			gid = user.DefaultGroupID
		}
	}

	var appKeyID uuid.UUID
	if appKey := UseAppKeyCtx(ctx); appKey != nil {
		appKeyID = appKey.ID
	}
	ctx = repo.WithHistoryActor(ctx, historyActorForContext(ctx))
	return Context{
		Context:         ctx,
		UID:             uid,
		GID:             gid,
		User:            user,
		HostedSessionID: UseHostedSessionCtx(ctx),
		AppKeyID:        appKeyID,
	}
}

func historyActorForContext(ctx context.Context) repo.HistoryActor {
	if ctx == nil {
		return systemHistoryActor()
	}
	user := UseUserCtx(ctx)
	if user == nil {
		return systemHistoryActor()
	}
	source := repo.HistorySourceWeb
	switch {
	case IsMCPChannel(ctx):
		source = repo.HistorySourceMCP
	case IsAppKeyAuth(ctx), IsAPIKeyAuth(ctx):
		source = repo.HistorySourceAPI
	}
	var appKeyID uuid.UUID
	if appKey := UseAppKeyCtx(ctx); appKey != nil {
		appKeyID = appKey.ID
	}
	return userHistoryActor(user, appKeyID, source)
}

func systemHistoryActor() repo.HistoryActor {
	return repo.HistoryActor{
		Name:   "System",
		Kind:   repo.HistoryActorSystem,
		Source: repo.HistorySourceSystem,
	}
}

func userHistoryActor(user *repo.UserOut, appKeyID uuid.UUID, source repo.HistorySource) repo.HistoryActor {
	if user == nil {
		return systemHistoryActor()
	}
	name := strings.TrimSpace(user.Name)
	if name == "" {
		name = strings.TrimSpace(user.Email)
	}
	if name == "" {
		name = user.ID.String()
	}
	actor := repo.HistoryActor{
		Name:   name,
		Kind:   repo.HistoryActorUser,
		Source: source,
	}
	if user.ID != uuid.Nil {
		id := user.ID
		actor.UserID = &id
	}
	if appKeyID != uuid.Nil {
		id := appKeyID
		actor.AppKeyID = &id
	}
	return actor
}

func withHistoryActorSource(
	ctx context.Context,
	user *repo.UserOut,
	appKeyID uuid.UUID,
	source repo.HistorySource,
) context.Context {
	var actor repo.HistoryActor
	if user != nil {
		actor = userHistoryActor(user, appKeyID, source)
	} else {
		actor = historyActorForContext(ctx)
		if actor.Kind != repo.HistoryActorUser {
			if existing := repo.HistoryActorFromContext(ctx); existing.Kind == repo.HistoryActorUser {
				actor = existing
			}
		}
		if actor.Kind == repo.HistoryActorUser {
			actor.Source = source
		}
	}
	return repo.WithHistoryActor(ctx, actor)
}

// SetUserCtx is a helper function that sets the ContextUser and ContextUserToken
// values within the context of a web request (or any context).
func SetUserCtx(ctx context.Context, user *repo.UserOut, token string) context.Context {
	ctx = context.WithValue(ctx, ContextUser, user)
	ctx = context.WithValue(ctx, ContextUserToken, token)
	return ctx
}

// UseUserCtx is a helper function that returns the user from the context.
func UseUserCtx(ctx context.Context) *repo.UserOut {
	if val := ctx.Value(ContextUser); val != nil {
		return val.(*repo.UserOut)
	}
	return nil
}

// UseTokenCtx is a helper function that returns the user token from the context.
func UseTokenCtx(ctx context.Context) string {
	if val := ctx.Value(ContextUserToken); val != nil {
		return val.(string)
	}
	return ""
}

// UseTenantCtx is a helper function that returns the tenant group ID from the context.
// Returns uuid.Nil if not set.
func UseTenantCtx(ctx context.Context) uuid.UUID {
	if val := ctx.Value(ContextTenant); val != nil {
		return val.(uuid.UUID)
	}
	return uuid.Nil
}

// SetTenantCtx is a helper function that sets the ContextTenant in the context.
func SetTenantCtx(ctx context.Context, tenantID uuid.UUID) context.Context {
	return context.WithValue(ctx, ContextTenant, tenantID)
}

// SetAPIKeyAuth marks the request context as authenticated via a static API
// key rather than a session token. Handlers that are session-specific (logout,
// refresh) consult this flag via IsAPIKeyAuth.
func SetAPIKeyAuth(ctx context.Context) context.Context {
	return context.WithValue(ctx, ContextAPIKey, true)
}

// IsAPIKeyAuth reports whether the current request was authenticated via a
// static API key.
func IsAPIKeyAuth(ctx context.Context) bool {
	v, _ := ctx.Value(ContextAPIKey).(bool)
	return v
}

// SetHostedSessionCtx records the hosted session bound to the request token.
func SetHostedSessionCtx(ctx context.Context, sessionID uuid.UUID) context.Context {
	return context.WithValue(ctx, ContextHostedSession, sessionID)
}

// UseHostedSessionCtx returns the hosted session bound to the request token,
// or uuid.Nil when the request does not use hosted identity.
func UseHostedSessionCtx(ctx context.Context) uuid.UUID {
	if val := ctx.Value(ContextHostedSession); val != nil {
		if id, ok := val.(uuid.UUID); ok {
			return id
		}
	}
	return uuid.Nil
}

// SetAppKeyCtx records the authenticated hosted App-key identity.
func SetAppKeyCtx(ctx context.Context, auth *AppKeyAuth) context.Context {
	return context.WithValue(ctx, ContextAppKey, auth)
}

// UseAppKeyCtx returns the authenticated hosted App-key identity, or nil.
func UseAppKeyCtx(ctx context.Context) *AppKeyAuth {
	if val := ctx.Value(ContextAppKey); val != nil {
		if auth, ok := val.(*AppKeyAuth); ok {
			return auth
		}
	}
	return nil
}

// IsAppKeyAuth reports whether the request was authenticated by a hosted App
// key rather than a browser session or a self-hosted user API key.
func IsAppKeyAuth(ctx context.Context) bool {
	return UseAppKeyCtx(ctx) != nil
}

// SetMCPChannelCtx marks a request accepted through the trusted internal MCP
// channel. Only the private listener sets this marker after verifying the
// dedicated channel credential; public requests carrying arbitrary headers
// never set it.
func SetMCPChannelCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, ContextMCPChannel, true)
}

// IsMCPChannel reports whether the request arrived through the verified
// internal MCP channel.
func IsMCPChannel(ctx context.Context) bool {
	v, _ := ctx.Value(ContextMCPChannel).(bool)
	return v
}
