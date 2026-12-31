package services

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func Test_SetAuthContext(t *testing.T) {
	user := &repo.UserOut{
		ID: uuid.New(),
	}

	token := uuid.New().String()

	ctx := SetUserCtx(context.Background(), user, token)

	ctxUser := UseUserCtx(ctx)

	assert.NotNil(t, ctxUser)
	assert.Equal(t, user.ID, ctxUser.ID)

	ctxUserToken := UseTokenCtx(ctx)
	assert.NotEmpty(t, ctxUserToken)
}

func Test_SetAuthContext_Nulls(t *testing.T) {
	ctx := SetUserCtx(context.Background(), nil, "")

	ctxUser := UseUserCtx(ctx)

	assert.Nil(t, ctxUser)

	ctxUserToken := UseTokenCtx(ctx)
	assert.Empty(t, ctxUserToken)
}

func Test_NewContextHistoryActorSources(t *testing.T) {
	user := &repo.UserOut{
		ID:    uuid.New(),
		Name:  "Alice",
		Email: "alice@example.com",
	}
	appKeyID := uuid.New()

	t.Run("web session", func(t *testing.T) {
		ctx := NewContext(SetUserCtx(context.Background(), user, "token"))
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, repo.HistoryActorUser, actor.Kind)
		assert.Equal(t, repo.HistorySourceWeb, actor.Source)
		assert.Equal(t, "Alice", actor.Name)
		require.NotNil(t, actor.UserID)
		assert.Equal(t, user.ID, *actor.UserID)
		assert.Nil(t, actor.AppKeyID)
	})

	t.Run("email fallback", func(t *testing.T) {
		emailOnly := *user
		emailOnly.Name = ""
		ctx := NewContext(SetUserCtx(context.Background(), &emailOnly, "token"))
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, "alice@example.com", actor.Name)
		assert.Equal(t, repo.HistorySourceWeb, actor.Source)
	})

	t.Run("app key is api source", func(t *testing.T) {
		base := SetUserCtx(context.Background(), user, "")
		base = SetAppKeyCtx(base, &AppKeyAuth{ID: appKeyID, UserID: user.ID})
		ctx := NewContext(base)
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, repo.HistorySourceAPI, actor.Source)
		assert.Equal(t, "Alice", actor.Name)
		require.NotNil(t, actor.AppKeyID)
		assert.Equal(t, appKeyID, *actor.AppKeyID)
	})

	t.Run("static api key is api source", func(t *testing.T) {
		base := SetAPIKeyAuth(SetUserCtx(context.Background(), user, "token"))
		ctx := NewContext(base)
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, repo.HistorySourceAPI, actor.Source)
	})

	t.Run("mcp channel is mcp source", func(t *testing.T) {
		base := SetUserCtx(context.Background(), user, "")
		base = SetAppKeyCtx(base, &AppKeyAuth{ID: appKeyID, UserID: user.ID})
		base = SetMCPChannelCtx(base)
		ctx := NewContext(base)
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, repo.HistorySourceMCP, actor.Source)
		assert.Equal(t, "Alice", actor.Name)
		require.NotNil(t, actor.AppKeyID)
		assert.Equal(t, appKeyID, *actor.AppKeyID)
	})

	t.Run("no user is system", func(t *testing.T) {
		ctx := NewContext(context.Background())
		actor := repo.HistoryActorFromContext(ctx.Context)
		assert.Equal(t, repo.HistoryActorSystem, actor.Kind)
		assert.Equal(t, repo.HistorySourceSystem, actor.Source)
		assert.Equal(t, "System", actor.Name)
		assert.Nil(t, actor.UserID)
		assert.Nil(t, actor.AppKeyID)
	})
}
