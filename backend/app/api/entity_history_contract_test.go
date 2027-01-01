package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestEntityHistoryContractSources(t *testing.T) {
	contractDir := filepath.Join("..", "..", "..", "docs", "contracts")

	schemaRaw, err := os.ReadFile(filepath.Join(contractDir, "entity-history-v1.schema.json"))
	require.NoError(t, err)
	var schema struct {
		Defs struct {
			HistoryEvent struct {
				Properties struct {
					Source struct {
						Enum []string `json:"enum"`
					} `json:"source"`
				} `json:"properties"`
			} `json:"historyEvent"`
		} `json:"$defs"`
	}
	require.NoError(t, json.Unmarshal(schemaRaw, &schema))
	expectedSources := []string{
		string(repo.HistorySourceWeb),
		string(repo.HistorySourceAPI),
		string(repo.HistorySourceMCP),
		string(repo.HistorySourceApp),
		string(repo.HistorySourceImport),
		string(repo.HistorySourceSystem),
	}
	assert.Equal(t, expectedSources, schema.Defs.HistoryEvent.Properties.Source.Enum,
		"entity history contract source enum must match the journal sources")
	assert.NotContains(t, schema.Defs.HistoryEvent.Properties.Source.Enum, "offline")

	examplesRaw, err := os.ReadFile(filepath.Join(contractDir, "entity-history-v1.examples.json"))
	require.NoError(t, err)
	var examples struct {
		Responses []struct {
			Response struct {
				Items []struct {
					Source string `json:"source"`
				} `json:"items"`
			} `json:"response"`
		} `json:"responses"`
		Events []struct {
			Event struct {
				Source string `json:"source"`
			} `json:"event"`
		} `json:"events"`
	}
	require.NoError(t, json.Unmarshal(examplesRaw, &examples))

	allowed := make(map[string]struct{}, len(expectedSources))
	for _, source := range expectedSources {
		allowed[source] = struct{}{}
	}
	sources := make(map[string]int)
	for _, response := range examples.Responses {
		for _, item := range response.Response.Items {
			_, ok := allowed[item.Source]
			assert.True(t, ok, "example response event source %q must be in the contract enum", item.Source)
			sources[item.Source]++
		}
	}
	for _, example := range examples.Events {
		_, ok := allowed[example.Event.Source]
		assert.True(t, ok, "example event source %q must be in the contract enum", example.Event.Source)
		sources[example.Event.Source]++
	}
	assert.Positive(t, sources[string(repo.HistorySourceApp)], "examples must cover the application source")
	assert.Zero(t, sources["offline"], "examples must not use the retired offline source")
}
