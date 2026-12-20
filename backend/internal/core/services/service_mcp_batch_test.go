package services

import (
	"errors"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestNormalizeMCPBatchRequestCanonicalHashAndNormalization(t *testing.T) {
	collection := uuid.New()
	command := uuid.New()
	first := uuid.New()
	second := uuid.New()
	patch := repo.EntityBatchPatch{Manufacturer: func() *string { value := "Acme"; return &value }()}

	normalized, firstHash, err := normalizeMCPBatchRequest(repo.EntityBatchRequest{
		CollectionID: collection,
		CommandID:    command,
		EntityIDs:    []uuid.UUID{second, first, second},
		Patch:        patch,
	})
	require.NoError(t, err)
	expectedIDs := []uuid.UUID{first, second}
	sort.Slice(expectedIDs, func(i, j int) bool { return expectedIDs[i].String() < expectedIDs[j].String() })
	assert.Equal(t, expectedIDs, normalized.EntityIDs)
	require.NotEmpty(t, firstHash)

	// Preview is an execution mode, not command content; reordering and
	// duplicate IDs normalize to the same content hash.
	preview := repo.EntityBatchRequest{
		CollectionID: collection,
		CommandID:    command,
		Preview:      true,
		EntityIDs:    []uuid.UUID{first, second},
		Patch:        patch,
	}
	_, secondHash, err := normalizeMCPBatchRequest(preview)
	require.NoError(t, err)
	assert.Equal(t, firstHash, secondHash)

	changed := preview
	changed.Patch = repo.EntityBatchPatch{Archived: func() *bool { value := true; return &value }()}
	_, changedHash, err := normalizeMCPBatchRequest(changed)
	require.NoError(t, err)
	assert.NotEqual(t, firstHash, changedHash)

	// The 500-ID ceiling applies to unique IDs after normalization.
	many := make([]uuid.UUID, repo.EntityBatchMaxEntities+1)
	for i := range many {
		many[i] = first
	}
	_, _, err = normalizeMCPBatchRequest(repo.EntityBatchRequest{
		CollectionID: collection,
		CommandID:    command,
		EntityIDs:    many,
		Patch:        patch,
	})
	require.NoError(t, err)
}

func TestNormalizeMCPBatchRequestRejectsClosedShapeViolations(t *testing.T) {
	collection := uuid.New()
	command := uuid.New()
	entityID := uuid.New()
	tagID := uuid.New()

	cases := map[string]repo.EntityBatchRequest{
		"neither selector": {
			CollectionID: collection, CommandID: command,
			Patch: repo.EntityBatchPatch{Manufacturer: func() *string { value := "x"; return &value }()},
		},
		"both selectors": {
			CollectionID: collection, CommandID: command,
			EntityIDs: []uuid.UUID{entityID},
			Filter:    &repo.EntityBatchFilter{Q: "camera"},
			Patch:     repo.EntityBatchPatch{Manufacturer: func() *string { value := "x"; return &value }()},
		},
		"empty entity ids": {
			CollectionID: collection, CommandID: command,
			EntityIDs: []uuid.UUID{},
			Patch:     repo.EntityBatchPatch{Manufacturer: func() *string { value := "x"; return &value }()},
		},
		"empty patch": {
			CollectionID: collection, CommandID: command,
			EntityIDs: []uuid.UUID{entityID},
		},
		"conflicting tag operations": {
			CollectionID: collection, CommandID: command,
			EntityIDs: []uuid.UUID{entityID},
			Patch: repo.EntityBatchPatch{Tags: &repo.EntityBatchTagOps{
				Add: []uuid.UUID{tagID}, Remove: []uuid.UUID{tagID},
			}},
		},
		"combined tag flags": {
			CollectionID: collection, CommandID: command,
			Filter: &repo.EntityBatchFilter{TagIDs: []uuid.UUID{tagID}, MatchAllTags: true, NegateTags: true},
			Patch:  repo.EntityBatchPatch{Manufacturer: func() *string { value := "x"; return &value }()},
		},
	}
	for name, request := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := normalizeMCPBatchRequest(request)
			require.Error(t, err)
			var invalid *MCPBatchInvalidParamsError
			assert.True(t, errors.As(err, &invalid), "expected invalid params error, got %T: %v", err, err)
		})
	}
}

func TestBatchUpdateMCPRequiresAppKeyContext(t *testing.T) {
	svc := &EntityService{}
	_, err := svc.BatchUpdateMCP(Context{}, repo.EntityBatchRequest{})
	require.Error(t, err)
	var invalid *MCPBatchInvalidParamsError
	assert.True(t, errors.As(err, &invalid))
}
