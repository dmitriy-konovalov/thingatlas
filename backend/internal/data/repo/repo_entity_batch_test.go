package repo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
)

type cappedSearchEngine struct {
	ids     []uuid.UUID
	maxHits int64
}

func (e cappedSearchEngine) Predicate(context.Context, uuid.UUID, string) (predicate.Entity, error) {
	return entity.IDIn(e.ids...), nil
}

func (e cappedSearchEngine) MaxHits() int64 {
	return e.maxHits
}

func TestEntityRepository_ExecuteEntityBatchRefusesCappedSearchTruncation(t *testing.T) {
	ctx := context.Background()
	itemType := useItemEntityType(t)
	first, err := tRepos.Entities.Create(ctx, tGroup.ID, EntityCreate{Name: "Capped First", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Entities.Delete(context.Background(), first.ID) })
	second, err := tRepos.Entities.Create(ctx, tGroup.ID, EntityCreate{Name: "Capped Second", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Entities.Delete(context.Background(), second.ID) })

	batchRepo := &EntityRepository{
		db:          tClient,
		bus:         tbus,
		attachments: tRepos.Attachments,
		search:      cappedSearchEngine{ids: []uuid.UUID{first.ID, second.ID}, maxHits: 2},
	}
	manufacturer := "Acme"
	_, err = batchRepo.ExecuteEntityBatch(ctx, tGroup.ID, uuid.New(), EntityBatchRequest{
		CollectionID: tGroup.ID,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter:       &EntityBatchFilter{Q: "capped"},
		Patch:        EntityBatchPatch{Manufacturer: &manufacturer},
	}, "hash")
	require.ErrorIs(t, err, ErrEntityBatchSearchTruncated)
}

func TestEntityRepository_ExecuteEntityBatchRejectsEmptyFilter(t *testing.T) {
	ctx := context.Background()
	manufacturer := "Acme"
	_, err := tRepos.Entities.ExecuteEntityBatch(ctx, tGroup.ID, uuid.New(), EntityBatchRequest{
		CollectionID: tGroup.ID,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter:       &EntityBatchFilter{IncludeArchived: true},
		Patch:        EntityBatchPatch{Manufacturer: &manufacturer},
	}, "hash")
	require.ErrorIs(t, err, ErrEntityBatchEmptyFilter)
}
