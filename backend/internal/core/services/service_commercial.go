package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// Commercial snapshot contract v1 validation errors. They map to the fixed
// acknowledgement codes in docs/hosted-commercial-snapshot-v1.md.
var (
	ErrCommercialInvalidSnapshot    = errors.New("invalidSnapshot")
	ErrCommercialUnsupportedVersion = errors.New("unsupportedVersion")
	ErrCommercialForbidden          = errors.New("forbidden")
)

const (
	commercialSnapshotVersion    = 1
	commercialMaxSafeInteger     = 9007199254740991
	commercialMaxValidity        = time.Hour
	commercialVersionField       = "version"
	commercialApplicationApplied = "applied"
	commercialPartialApplication = "partiallyApplied"
)

var commercialTimestampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-5][0-9]Z$`)

// CommercialService validates and records snapshots from the commercial
// service. It never trusts a browser or user credential; delivery is
// authenticated at the HTTP boundary with the dedicated instance credential.
type CommercialService struct {
	repos *repo.AllRepos
}

type commercialSnapshotRequest struct {
	Version              *int64                     `json:"version"`
	InstanceID           *string                    `json:"instanceId"`
	CustomerKey          *commercialCustomerKey     `json:"customerKey"`
	Revision             *int64                     `json:"revision"`
	IssuedAt             *string                    `json:"issuedAt"`
	ExpiresAt            *string                    `json:"expiresAt"`
	OwnedCollections     *commercialOwnedRequest    `json:"ownedCollections"`
	PersonalCapabilities *commercialPersonalRequest `json:"personalCapabilities"`
	Metadata             map[string]json.RawMessage `json:"metadata"`
}

type commercialCustomerKey struct {
	Iss *string `json:"iss"`
	Sub *string `json:"sub"`
}

type commercialScopeRequest struct {
	Status               *string                    `json:"status"`
	Features             []string                   `json:"features"`
	RequiredRestrictions map[string]json.RawMessage `json:"requiredRestrictions"`
	Metadata             map[string]json.RawMessage `json:"metadata"`
}

type commercialOwnedRequest struct {
	commercialScopeRequest
	CollectionSlots *int64                     `json:"collectionSlots"`
	Limits          map[string]json.RawMessage `json:"limits"`
}

type commercialPersonalRequest struct {
	commercialScopeRequest
}

// CommercialAcknowledgement is the recorded interpretation returned to the
// commercial service. It always describes the snapshot currently stored, not
// necessarily the submitted one.
type CommercialAcknowledgement struct {
	Version     int64                          `json:"version"`
	InstanceID  string                         `json:"instanceId"`
	CustomerKey CommercialCustomerKey          `json:"customerKey"`
	Revision    int64                          `json:"revision"`
	ExpiresAt   string                         `json:"expiresAt"`
	Delivery    string                         `json:"delivery"`
	Application string                         `json:"application"`
	Scopes      CommercialAcknowledgementScope `json:"scopes"`
}

type CommercialCustomerKey struct {
	Iss string `json:"iss"`
	Sub string `json:"sub"`
}

type CommercialAcknowledgementScope struct {
	OwnedCollections     string `json:"ownedCollections"`
	PersonalCapabilities string `json:"personalCapabilities"`
}

// DeliverCommercialSnapshot validates one v1 delivery and records it if it is
// a new revision. The expectedInstanceID is the deployment's own stable UUID.
func (svc *CommercialService) DeliverCommercialSnapshot(ctx context.Context, expectedInstanceID string, body []byte, now time.Time) (CommercialAcknowledgement, error) {
	if err := rejectDuplicateCommercialMembers(body); err != nil {
		return CommercialAcknowledgement{}, ErrCommercialInvalidSnapshot
	}
	instanceID, err := readCommercialInstanceID(body)
	if err != nil {
		return CommercialAcknowledgement{}, ErrCommercialInvalidSnapshot
	}
	if instanceID != expectedInstanceID {
		return CommercialAcknowledgement{}, ErrCommercialForbidden
	}
	version, err := readCommercialVersion(body)
	if err != nil {
		return CommercialAcknowledgement{}, ErrCommercialInvalidSnapshot
	}
	if version != commercialSnapshotVersion {
		return CommercialAcknowledgement{}, ErrCommercialUnsupportedVersion
	}

	snapshot, err := parseCommercialSnapshot(body, now)
	if err != nil {
		return CommercialAcknowledgement{}, err
	}

	recorded, delivery, err := svc.repos.Commercial.RecordCommercialSnapshot(ctx, snapshot)
	if err != nil {
		return CommercialAcknowledgement{}, err
	}
	return acknowledgementFromSnapshot(recorded, delivery), nil
}

// rejectDuplicateCommercialMembers enforces unique JSON member names at every
// object level. encoding/json silently keeps the last duplicate, which would
// let a malformed delivery select one revision or scope while being compared
// under another.
func rejectDuplicateCommercialMembers(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := scanCommercialJSON(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON content")
	}
	return nil
}

func scanCommercialJSON(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("object member name is not a string")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate member %q", key)
			}
			seen[key] = struct{}{}
			if err := scanCommercialJSON(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanCommercialJSON(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	default:
		return errors.New("unexpected JSON delimiter")
	}
}

func readCommercialInstanceID(body []byte) (string, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return "", err
	}
	raw, ok := object["instanceId"]
	if !ok {
		return "", errors.New("missing instanceId")
	}
	var instanceID string
	if err := json.Unmarshal(raw, &instanceID); err != nil {
		return "", err
	}
	if !canonicalInstanceID(instanceID) {
		return "", errors.New("instanceId is not a canonical UUID")
	}
	return instanceID, nil
}

func readCommercialVersion(body []byte) (int64, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return 0, err
	}
	raw, ok := object[commercialVersionField]
	if !ok {
		return 0, errors.New("missing version")
	}
	var version int64
	if err := json.Unmarshal(raw, &version); err != nil {
		return 0, err
	}
	if version < 1 || version > commercialMaxSafeInteger {
		return 0, errors.New("version out of range")
	}
	return version, nil
}

// validateCommercialMemberNames enforces exact, case-sensitive member names.
// encoding/json matches struct fields case-insensitively, while the contract
// requires exact names and rejects anything outside the version's schema.
func validateCommercialMemberNames(body []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return err
	}
	if !exactMemberNames(top,
		"version", "instanceId", "customerKey", "revision", "issuedAt",
		"expiresAt", "ownedCollections", "personalCapabilities", "metadata") {
		return errors.New("unknown top-level member")
	}

	var customerKey map[string]json.RawMessage
	if err := json.Unmarshal(top["customerKey"], &customerKey); err != nil {
		return err
	}
	if !exactMemberNames(customerKey, "iss", "sub") {
		return errors.New("unknown customerKey member")
	}

	var owned map[string]json.RawMessage
	if err := json.Unmarshal(top["ownedCollections"], &owned); err != nil {
		return err
	}
	if !exactMemberNames(owned,
		"status", "features", "requiredRestrictions", "metadata",
		"collectionSlots", "limits") {
		return errors.New("unknown ownedCollections member")
	}

	var personal map[string]json.RawMessage
	if err := json.Unmarshal(top["personalCapabilities"], &personal); err != nil {
		return err
	}
	if !exactMemberNames(personal, "status", "features", "requiredRestrictions", "metadata") {
		return errors.New("unknown personalCapabilities member")
	}
	for _, raw := range []json.RawMessage{top["metadata"], owned["metadata"], personal["metadata"]} {
		if raw != nil && !isJSONObject(raw) {
			return errors.New("metadata must be an object")
		}
	}
	return nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func exactMemberNames(members map[string]json.RawMessage, allowed ...string) bool {
	known := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		known[name] = struct{}{}
	}
	for name := range members {
		if _, ok := known[name]; !ok {
			return false
		}
	}
	return true
}

func parseCommercialSnapshot(body []byte, now time.Time) (repo.CommercialSnapshot, error) {
	if err := validateCommercialMemberNames(body); err != nil {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	var request commercialSnapshotRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}

	if request.InstanceID == nil || !canonicalInstanceID(*request.InstanceID) {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	if request.CustomerKey == nil || request.CustomerKey.Iss == nil || request.CustomerKey.Sub == nil {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	issuer, subject := *request.CustomerKey.Iss, *request.CustomerKey.Sub
	if !validIssuer(issuer) || subject == "" {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	if request.Revision == nil || *request.Revision < 1 || *request.Revision > commercialMaxSafeInteger {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	issuedAt, expiresAt, err := parseCommercialValidity(request.IssuedAt, request.ExpiresAt, now)
	if err != nil {
		return repo.CommercialSnapshot{}, err
	}
	if request.OwnedCollections == nil || request.PersonalCapabilities == nil {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}
	owned, err := parseOwnedScope(request.OwnedCollections)
	if err != nil {
		return repo.CommercialSnapshot{}, err
	}
	personal, err := parsePersonalScope(request.PersonalCapabilities)
	if err != nil {
		return repo.CommercialSnapshot{}, err
	}

	canonical, err := canonicalJSON(body)
	if err != nil {
		return repo.CommercialSnapshot{}, ErrCommercialInvalidSnapshot
	}

	return repo.CommercialSnapshot{
		InstanceID:           *request.InstanceID,
		Issuer:               issuer,
		Subject:              subject,
		Version:              commercialSnapshotVersion,
		Revision:             *request.Revision,
		IssuedAt:             issuedAt,
		ExpiresAt:            expiresAt,
		ReceivedAt:           now,
		OwnedStatus:          owned.status,
		PersonalStatus:       personal.status,
		PersonalFeatures:     personal.features,
		CollectionSlots:      owned.collectionSlots,
		ItemsLimit:           owned.itemsLimit,
		AttachmentBytesLimit: owned.attachmentBytesLimit,
		GuestsLimit:          owned.guestsLimit,
		CanonicalContent:     canonical,
	}, nil
}

type parsedOwnedScope struct {
	status               repo.CommercialScopeOutcome
	collectionSlots      int64
	itemsLimit           int64
	attachmentBytesLimit int64
	// guestsLimit is nil when the snapshot carries no guest allowance, which
	// means the owner's guest membership is not limited by the commercial
	// statement. Zero is a real limit.
	guestsLimit *int64
}

func parseOwnedScope(request *commercialOwnedRequest) (parsedOwnedScope, error) {
	status, _, unsupported, err := parseScope(&request.commercialScopeRequest)
	if err != nil {
		return parsedOwnedScope{}, err
	}
	if request.CollectionSlots == nil || *request.CollectionSlots < 0 || *request.CollectionSlots > commercialMaxSafeInteger {
		return parsedOwnedScope{}, ErrCommercialInvalidSnapshot
	}
	if request.Limits == nil {
		return parsedOwnedScope{}, ErrCommercialInvalidSnapshot
	}
	items, ok := request.Limits["items"]
	if !ok {
		return parsedOwnedScope{}, ErrCommercialInvalidSnapshot
	}
	attachmentBytes, ok := request.Limits["attachmentBytes"]
	if !ok {
		return parsedOwnedScope{}, ErrCommercialInvalidSnapshot
	}
	itemsLimit, err := parseNonNegativeSafeInteger(items)
	if err != nil {
		return parsedOwnedScope{}, err
	}
	attachmentLimit, err := parseNonNegativeSafeInteger(attachmentBytes)
	if err != nil {
		return parsedOwnedScope{}, err
	}
	// guests is optional: an older or intentionally unlimited snapshot omits
	// it, and a required field would reject every previously valid delivery.
	var guestsLimit *int64
	if guests, ok := request.Limits["guests"]; ok {
		limit, err := parseNonNegativeSafeInteger(guests)
		if err != nil {
			return parsedOwnedScope{}, err
		}
		guestsLimit = &limit
	}
	for name := range request.Limits {
		if name == "" {
			return parsedOwnedScope{}, ErrCommercialInvalidSnapshot
		}
		if name != "items" && name != "attachmentBytes" && name != "guests" {
			unsupported = true
		}
	}
	if unsupported {
		status = repo.CommercialUnsupported
	}
	return parsedOwnedScope{
		status:               status,
		collectionSlots:      *request.CollectionSlots,
		itemsLimit:           itemsLimit,
		attachmentBytesLimit: attachmentLimit,
		guestsLimit:          guestsLimit,
	}, nil
}

type parsedPersonalScope struct {
	status   repo.CommercialScopeOutcome
	features []string
}

// commercialPersonalFeatures is the set of personal capabilities this core
// understands in v1. An unknown feature name grants nothing, so it is dropped
// from the recorded grant instead of being retained as if it were usable by a
// later release. Optional, non-granting data belongs in metadata.
var commercialPersonalFeatures = map[string]struct{}{
	"mcp": {},
}

func parsePersonalScope(request *commercialPersonalRequest) (parsedPersonalScope, error) {
	status, features, unsupported, err := parseScope(&request.commercialScopeRequest)
	if err != nil {
		return parsedPersonalScope{}, err
	}
	if unsupported {
		status = repo.CommercialUnsupported
	}
	recorded := make([]string, 0, len(features))
	for _, feature := range features {
		if _, known := commercialPersonalFeatures[feature]; known {
			recorded = append(recorded, feature)
		}
	}
	return parsedPersonalScope{status: status, features: recorded}, nil
}

func parseScope(request *commercialScopeRequest) (repo.CommercialScopeOutcome, []string, bool, error) {
	if request.Status == nil || *request.Status == "" || request.Features == nil || request.RequiredRestrictions == nil {
		return "", nil, false, ErrCommercialInvalidSnapshot
	}
	for _, feature := range request.Features {
		if feature == "" {
			return "", nil, false, ErrCommercialInvalidSnapshot
		}
	}
	if !uniqueStrings(request.Features) {
		return "", nil, false, ErrCommercialInvalidSnapshot
	}
	for name := range request.RequiredRestrictions {
		if name == "" {
			return "", nil, false, ErrCommercialInvalidSnapshot
		}
	}

	unsupported := len(request.RequiredRestrictions) > 0
	status := repo.CommercialScopeOutcome(*request.Status)
	switch status {
	case repo.CommercialEnabled, repo.CommercialDisabled:
	default:
		status = repo.CommercialUnsupported
		unsupported = true
	}
	return status, request.Features, unsupported, nil
}

func parseCommercialValidity(issuedRaw, expiresRaw *string, now time.Time) (time.Time, time.Time, error) {
	if issuedRaw == nil || expiresRaw == nil ||
		!commercialTimestampPattern.MatchString(*issuedRaw) || !commercialTimestampPattern.MatchString(*expiresRaw) {
		return time.Time{}, time.Time{}, ErrCommercialInvalidSnapshot
	}
	issuedAt, err := time.Parse(time.RFC3339, *issuedRaw)
	if err != nil {
		return time.Time{}, time.Time{}, ErrCommercialInvalidSnapshot
	}
	expiresAt, err := time.Parse(time.RFC3339, *expiresRaw)
	if err != nil {
		return time.Time{}, time.Time{}, ErrCommercialInvalidSnapshot
	}
	if !issuedAt.Before(expiresAt) || expiresAt.Sub(issuedAt) > commercialMaxValidity || issuedAt.After(now) {
		return time.Time{}, time.Time{}, ErrCommercialInvalidSnapshot
	}
	return issuedAt.UTC(), expiresAt.UTC(), nil
}

func parseNonNegativeSafeInteger(raw json.RawMessage) (int64, error) {
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, ErrCommercialInvalidSnapshot
	}
	if value < 0 || value > commercialMaxSafeInteger {
		return 0, ErrCommercialInvalidSnapshot
	}
	return value, nil
}

func canonicalInstanceID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed != uuid.Nil && parsed.String() == value
}

func validIssuer(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	return parsed.Scheme == "https" && parsed.Host != "" && parsed.Hostname() != "" &&
		parsed.RawQuery == "" && parsed.Fragment == "" && parsed.User == nil &&
		!strings.HasPrefix(parsed.Host, ":")
}

func uniqueStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func acknowledgementFromSnapshot(snapshot repo.CommercialSnapshot, delivery repo.CommercialDelivery) CommercialAcknowledgement {
	application := commercialApplicationApplied
	if snapshot.OwnedStatus == repo.CommercialUnsupported || snapshot.PersonalStatus == repo.CommercialUnsupported {
		application = commercialPartialApplication
	}
	return CommercialAcknowledgement{
		Version:    snapshot.Version,
		InstanceID: snapshot.InstanceID,
		CustomerKey: CommercialCustomerKey{
			Iss: snapshot.Issuer,
			Sub: snapshot.Subject,
		},
		Revision:    snapshot.Revision,
		ExpiresAt:   snapshot.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		Delivery:    string(delivery),
		Application: application,
		Scopes: CommercialAcknowledgementScope{
			OwnedCollections:     string(snapshot.OwnedStatus),
			PersonalCapabilities: string(snapshot.PersonalStatus),
		},
	}
}

// canonicalJSON returns an RFC 8785-style canonical form. Snapshot values are
// integers, strings, booleans, arrays and objects, so sorting object members
// and normalizing numbers is enough to compare same-revision content.
func canonicalJSON(raw []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := writeCanonicalJSON(&out, value); err != nil {
		return "", err
	}
	return out.String(), nil
}

func writeCanonicalJSON(out *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if typed {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case string:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return err
		}
		out.Write(encoded)
	case json.Number:
		normalized, err := canonicalNumber(string(typed))
		if err != nil {
			return err
		}
		out.WriteString(normalized)
	case []any:
		out.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeCanonicalJSON(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			encoded, err := json.Marshal(key)
			if err != nil {
				return err
			}
			out.Write(encoded)
			out.WriteByte(':')
			if err := writeCanonicalJSON(out, typed[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return fmt.Errorf("unsupported JSON value %T", value)
	}
	return nil
}

func canonicalNumber(value string) (string, error) {
	if integer, err := strconv.ParseInt(value, 10, 64); err == nil {
		return strconv.FormatInt(integer, 10), nil
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat(number, 'g', -1, 64), nil
}
