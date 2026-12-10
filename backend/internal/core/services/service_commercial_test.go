package services

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func commercialTestBody(status, restrictions, ownedExtra string, issuedAt, expiresAt time.Time) string {
	return fmt.Sprintf(`{
		"version": 1,
		"instanceId": "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		"customerKey": {"iss": "https://identity.example.test", "sub": "example-user-001"},
		"revision": 1,
		"issuedAt": %q,
		"expiresAt": %q,
		"ownedCollections": {
			"status": %q,
			"features": [],
			"requiredRestrictions": %s,
			"collectionSlots": 2,
			"limits": {"items": 100, "attachmentBytes": 200%s}
		},
		"personalCapabilities": {
			"status": "enabled",
			"features": ["mcp", "unknown-optional"],
			"requiredRestrictions": {}
		}
	}`,
		issuedAt.UTC().Format("2006-01-02T15:04:05Z"),
		expiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		status, restrictions, ownedExtra)
}

func TestParseCommercialSnapshotScopesAndValidity(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	validIssued, validExpires := now.Add(-time.Minute), now.Add(30*time.Minute)

	snapshot, err := parseCommercialSnapshot([]byte(commercialTestBody("enabled", "{}", "", validIssued, validExpires)), now)
	require.NoError(t, err)
	require.Equal(t, repo.CommercialEnabled, snapshot.OwnedStatus)
	require.Equal(t, int64(2), snapshot.CollectionSlots)
	require.Nil(t, snapshot.GuestsLimit,
		"a snapshot without guests leaves the owner's guest membership unlimited")
	require.Equal(t, []string{"mcp"}, snapshot.PersonalFeatures,
		"only recognized v1 features are recorded; an unknown optional feature grants nothing")

	withGuests, err := parseCommercialSnapshot([]byte(commercialTestBody("enabled", "{}", `, "guests": 7`, validIssued, validExpires)), now)
	require.NoError(t, err)
	require.NotNil(t, withGuests.GuestsLimit)
	require.Equal(t, int64(7), *withGuests.GuestsLimit)

	zeroGuests, err := parseCommercialSnapshot([]byte(commercialTestBody("enabled", "{}", `, "guests": 0`, validIssued, validExpires)), now)
	require.NoError(t, err)
	require.NotNil(t, zeroGuests.GuestsLimit)
	require.Equal(t, int64(0), *zeroGuests.GuestsLimit, "zero is a real allowance, not an absent limit")

	unsupportedStatus, err := parseCommercialSnapshot([]byte(commercialTestBody("paused", "{}", "", validIssued, validExpires)), now)
	require.NoError(t, err)
	require.Equal(t, repo.CommercialUnsupported, unsupportedStatus.OwnedStatus)

	restricted, err := parseCommercialSnapshot([]byte(commercialTestBody("enabled", `{"exampleMandatory":true}`, "", validIssued, validExpires)), now)
	require.NoError(t, err)
	require.Equal(t, repo.CommercialUnsupported, restricted.OwnedStatus)
	require.Equal(t, repo.CommercialEnabled, restricted.PersonalStatus)

	unknownLimit, err := parseCommercialSnapshot([]byte(commercialTestBody("enabled", "{}", `, "exampleLabels": 20`, validIssued, validExpires)), now)
	require.NoError(t, err)
	require.Equal(t, repo.CommercialUnsupported, unknownLimit.OwnedStatus)
}

func TestParseCommercialSnapshotRejectsInvalidInput(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	validIssued, validExpires := now.Add(-time.Minute), now.Add(30*time.Minute)
	valid := commercialTestBody("enabled", "{}", "", validIssued, validExpires)

	cases := map[string]string{
		"future issuedAt":      commercialTestBody("enabled", "{}", "", now.Add(time.Minute), now.Add(30*time.Minute)),
		"zero interval":        commercialTestBody("enabled", "{}", "", now, now),
		"interval too long":    commercialTestBody("enabled", "{}", "", now, now.Add(2*time.Hour)),
		"missing owned scope":  strings.Replace(valid, `"ownedCollections"`, `"ownedCollectionsX"`, 1),
		"case-sensitive field": strings.Replace(valid, `"status": "enabled"`, `"Status": "enabled"`, 1),
		"duplicate feature": strings.Replace(valid,
			`"features": ["mcp", "unknown-optional"]`, `"features": ["mcp", "mcp"]`, 1),
		"empty feature": strings.Replace(valid,
			`"features": ["mcp", "unknown-optional"]`, `"features": [""]`, 1),
		"negative guest limit": commercialTestBody("enabled", "{}", `, "guests": -1`, validIssued, validExpires),
		"guest limit over safe range": commercialTestBody("enabled", "{}",
			`, "guests": 9007199254740992`, validIssued, validExpires),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseCommercialSnapshot([]byte(body), now)
			require.ErrorIs(t, err, ErrCommercialInvalidSnapshot)
		})
	}
}

func TestCommercialCanonicalJSONIgnoresMemberOrderAndWhitespace(t *testing.T) {
	first, err := canonicalJSON([]byte(`{"b":2,"a":{"y":[1,true],"x":"z"}}`))
	require.NoError(t, err)
	second, err := canonicalJSON([]byte("{\n  \"a\": {\"x\": \"z\", \"y\": [1, true]},\n  \"b\": 2.0\n}"))
	require.NoError(t, err)

	require.JSONEq(t, first, second)
	require.Contains(t, first, `"a":{"x":"z","y":[1,true]}`)
}

func TestCommercialCanonicalJSONKeepsArrayOrder(t *testing.T) {
	first, err := canonicalJSON([]byte(`{"features":["mcp","other"]}`))
	require.NoError(t, err)
	second, err := canonicalJSON([]byte(`{"features":["other","mcp"]}`))
	require.NoError(t, err)

	require.NotEqual(t, first, second)
}
