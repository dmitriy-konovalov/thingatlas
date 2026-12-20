package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

var (
	ErrAppKeyInvalidName             = errors.New("app key name must be between 1 and 255 bytes")
	ErrAppKeyExpiryInvalid           = errors.New("app key expiration must be in the future")
	ErrAppKeyExpiryConflict          = errors.New("expiresAt and noExpiration cannot be combined")
	ErrAppKeyCollectionsRequired     = errors.New("at least one collection permission is required")
	ErrAppKeyCollectionDuplicate     = errors.New("each collection can be selected only once")
	ErrAppKeyCollectionAccessInvalid = errors.New("collection access must be read or write")
	ErrAppKeyCollectionUnavailable   = errors.New("collection is not available for this app key")
	ErrAppKeyInvalid                 = errors.New("valid authorization token is required")
	ErrAppKeyRevoked                 = errors.New("app key is no longer authorized")
	ErrAppKeyExpired                 = errors.New("app key has expired")
	ErrAppKeyForbidden               = errors.New("app key is not allowed for this route or collection")
	ErrAppKeyUnavailable             = errors.New("app key authentication is unavailable")
	ErrAppKeyAccountDenied           = errors.New("hosted account is not allowed")
	ErrMCPNotEnabled                 = errors.New("MCP is not enabled for this account")
	ErrMCPEntitlementUnavailable     = errors.New("MCP entitlement is unavailable")
)

const defaultAppKeyTTL = 30 * 24 * time.Hour

type AppKeyCollectionRequest struct {
	CollectionID uuid.UUID
	Access       repo.AppKeyAccess
}

type AppKeyCreateRequest struct {
	Name         string
	ExpiresAt    *time.Time
	NoExpiration bool
	Collections  []AppKeyCollectionRequest
}

// AppKeyService owns hosted App-key issuance, revocation and the effective
// access checks that combine the key's fixed permissions with the owner's
// current account, membership and collection state.
type AppKeyService struct {
	repos *repo.AllRepos
	group *GroupService
	// AccountStatus is the cabinet admission check. When nil, app-key working
	// access and issuance fail closed.
	AccountStatus *HostedAccountStatusService
	// Now is replaceable in tests.
	Now func() time.Time
}

func newAppKeyService(repos *repo.AllRepos, group *GroupService) *AppKeyService {
	return &AppKeyService{repos: repos, group: group, Now: time.Now}
}

func (svc *AppKeyService) now() time.Time {
	if svc.Now != nil {
		return svc.Now()
	}
	return time.Now()
}

func (svc *AppKeyService) Create(ctx Context, req AppKeyCreateRequest) (repo.AppKeyCreatedOut, error) {
	if ctx.User == nil || ctx.User.ID == uuid.Nil {
		return repo.AppKeyCreatedOut{}, ErrAppKeyInvalid
	}
	if ctx.User.OidcIssuer == nil || ctx.User.OidcSubject == nil ||
		*ctx.User.OidcIssuer == "" || *ctx.User.OidcSubject == "" {
		return repo.AppKeyCreatedOut{}, repo.ErrHostedIdentityRequired
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 255 {
		return repo.AppKeyCreatedOut{}, ErrAppKeyInvalidName
	}

	now := svc.now().UTC()
	var expiresAt *time.Time
	switch {
	case req.NoExpiration:
		if req.ExpiresAt != nil {
			return repo.AppKeyCreatedOut{}, ErrAppKeyExpiryConflict
		}
	case req.ExpiresAt == nil:
		expires := now.Add(defaultAppKeyTTL)
		expiresAt = &expires
	default:
		expires := req.ExpiresAt.UTC()
		if !expires.After(now) {
			return repo.AppKeyCreatedOut{}, ErrAppKeyExpiryInvalid
		}
		expiresAt = &expires
	}

	if len(req.Collections) == 0 {
		return repo.AppKeyCreatedOut{}, ErrAppKeyCollectionsRequired
	}
	seen := make(map[uuid.UUID]struct{}, len(req.Collections))
	collections := make([]repo.AppKeyCollectionCreate, 0, len(req.Collections))
	for _, selected := range req.Collections {
		if selected.CollectionID == uuid.Nil {
			return repo.AppKeyCreatedOut{}, ErrAppKeyCollectionUnavailable
		}
		if _, duplicate := seen[selected.CollectionID]; duplicate {
			return repo.AppKeyCreatedOut{}, ErrAppKeyCollectionDuplicate
		}
		seen[selected.CollectionID] = struct{}{}
		if selected.Access != repo.AppKeyAccessRead && selected.Access != repo.AppKeyAccessWrite {
			return repo.AppKeyCreatedOut{}, ErrAppKeyCollectionAccessInvalid
		}
		collections = append(collections, repo.AppKeyCollectionCreate{
			CollectionID: selected.CollectionID,
			Access:       selected.Access,
		})
	}

	for _, selected := range collections {
		if svc.group != nil {
			if err := svc.group.CheckVerifiedCollection(ctx.Context, selected.CollectionID); err != nil {
				return repo.AppKeyCreatedOut{}, err
			}
		}
		usable, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx.Context, ctx.UID, selected.CollectionID)
		if err != nil {
			return repo.AppKeyCreatedOut{}, err
		}
		if !usable {
			return repo.AppKeyCreatedOut{}, ErrAppKeyCollectionUnavailable
		}
	}

	// Recheck the authoritative admission freshly before issuing a new
	// credential; a cached positive answer inside its lease is not enough.
	if svc.AccountStatus == nil {
		return repo.AppKeyCreatedOut{}, ErrHostedAccountStatusUnavailable
	}
	allowed, err := svc.AccountStatus.CheckFresh(ctx.Context, *ctx.User.OidcIssuer, *ctx.User.OidcSubject)
	if err != nil {
		return repo.AppKeyCreatedOut{}, ErrHostedAccountStatusUnavailable
	}
	if !allowed {
		return repo.AppKeyCreatedOut{}, ErrAppKeyAccountDenied
	}

	if !hasher.APIKeyPepperConfigured() {
		return repo.AppKeyCreatedOut{}, ErrAppKeyUnavailable
	}
	token := hasher.GenerateAPIKeyCtx(ctx.Context)
	created, err := svc.repos.AppKeys.Create(ctx.Context, repo.AppKeyCreate{
		UserID:      ctx.UID,
		Issuer:      *ctx.User.OidcIssuer,
		Subject:     *ctx.User.OidcSubject,
		Name:        name,
		TokenHash:   token.Hash,
		ExpiresAt:   expiresAt,
		Collections: collections,
	})
	if err != nil {
		return repo.AppKeyCreatedOut{}, err
	}
	oplog.Info(ctx.Context, oplog.EventHostedAppKey).
		Str("code", "created").
		Str("app_key_id", created.ID.String()).
		Int("collection_count", len(created.Collections)).
		Msg("hosted app key created")
	return repo.AppKeyCreatedOut{AppKeyOut: created, Token: token.Raw}, nil
}

func (svc *AppKeyService) List(ctx Context) ([]repo.AppKeyOut, error) {
	return svc.repos.AppKeys.ListByUser(ctx.Context, ctx.UID)
}

func (svc *AppKeyService) Revoke(ctx Context, id uuid.UUID) error {
	if err := svc.repos.AppKeys.Revoke(ctx.Context, ctx.UID, id, svc.now(), "user_revoked"); err != nil {
		return err
	}
	oplog.Info(ctx.Context, oplog.EventHostedAppKey).
		Str("code", "revoked").
		Str("app_key_id", id.String()).
		Msg("hosted app key revoked")
	return nil
}

// Lookup authenticates a raw App-key secret by its keyed hash. It checks the
// key's expiry, revocation and exact binding to the current local profile but
// deliberately does not call the account status dependency: revoked or
// expired keys must not trigger an IdP check.
func (svc *AppKeyService) Lookup(ctx context.Context, rawSecret string) (repo.AppKeyOut, error) {
	if !hasher.APIKeyPepperConfigured() {
		return repo.AppKeyOut{}, ErrAppKeyUnavailable
	}
	key, err := svc.repos.AppKeys.GetByTokenHash(ctx, hasher.HashAPIKey(rawSecret))
	if err != nil {
		if ent.IsNotFound(err) {
			return repo.AppKeyOut{}, ErrAppKeyInvalid
		}
		return repo.AppKeyOut{}, err
	}
	if key.RevokedAt != nil {
		return repo.AppKeyOut{}, ErrAppKeyRevoked
	}
	now := svc.now()
	if key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
		return repo.AppKeyOut{}, ErrAppKeyExpired
	}
	if _, err := svc.LoadProfile(ctx, key); err != nil {
		return repo.AppKeyOut{}, err
	}
	return key, nil
}

func profileMatchesAppKey(key repo.AppKeyOut, profile repo.UserOut) bool {
	return profile.OidcIssuer != nil && profile.OidcSubject != nil &&
		*profile.OidcIssuer == key.Issuer && *profile.OidcSubject == key.Subject
}

// LoadProfile returns the local profile bound to a key after verifying that
// the profile still carries the key's exact hosted identity.
func (svc *AppKeyService) LoadProfile(ctx context.Context, key repo.AppKeyOut) (repo.UserOut, error) {
	profile, err := svc.repos.Users.GetOneID(ctx, key.UserID)
	if err != nil {
		if ent.IsNotFound(err) {
			return repo.UserOut{}, ErrAppKeyRevoked
		}
		return repo.UserOut{}, err
	}
	if !profileMatchesAppKey(key, profile) {
		return repo.UserOut{}, ErrAppKeyRevoked
	}
	return profile, nil
}

// CheckAccount checks the owner's current admission. fresh bypasses the
// positive lease and is used before issuing a new key.
func (svc *AppKeyService) CheckAccount(ctx context.Context, issuer, subject string, fresh bool) error {
	if svc.AccountStatus == nil {
		return ErrHostedAccountStatusUnavailable
	}
	var (
		allowed bool
		err     error
	)
	if fresh {
		allowed, err = svc.AccountStatus.CheckFresh(ctx, issuer, subject)
	} else {
		allowed, err = svc.AccountStatus.Status(ctx, issuer, subject)
	}
	if err != nil {
		return ErrHostedAccountStatusUnavailable
	}
	if !allowed {
		return ErrAppKeyAccountDenied
	}
	return nil
}

// CollectionAccess checks the key's immutable permission and the owner's
// current membership and ordinary collection access. Membership is read from
// the working database, independent of the account status cache.
func (svc *AppKeyService) CollectionAccess(ctx context.Context, key repo.AppKeyOut, collectionID uuid.UUID, required repo.AppKeyAccess) error {
	var granted repo.AppKeyAccess
	found := false
	for _, permission := range key.Collections {
		if permission.CollectionID == collectionID {
			granted = permission.Access
			found = true
			break
		}
	}
	if !found || !granted.Allows(required) {
		return ErrAppKeyForbidden
	}
	if svc.group != nil {
		if err := svc.group.CheckVerifiedCollection(ctx, collectionID); err != nil {
			return err
		}
	}
	usable, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx, key.UserID, collectionID)
	if err != nil {
		return err
	}
	if !usable {
		return ErrAppKeyForbidden
	}
	return nil
}

// CheckMCP verifies the acting user's own fresh, restore-valid, enabled
// personal capability containing mcp. It deliberately does not consult
// ownedCollections: collection access remains a separate ordinary-access rule.
// A missing or unusable grant is ErrMCPNotEnabled; a failed snapshot or restore
// read is ErrMCPEntitlementUnavailable and never becomes an empty grant.
func (svc *AppKeyService) CheckMCP(ctx context.Context, issuer, subject string) error {
	if issuer == "" || subject == "" || svc.repos == nil || svc.repos.Commercial == nil {
		return ErrMCPEntitlementUnavailable
	}
	usable, err := svc.repos.Commercial.MCPEntitlementUsable(ctx, issuer, subject, svc.now())
	if err != nil {
		return ErrMCPEntitlementUnavailable
	}
	if !usable {
		return ErrMCPNotEnabled
	}
	return nil
}

// AuthorizeActive is the background and streaming recheck for a key by ID. It
// verifies revocation, expiry, profile binding, collection permission and
// membership before consulting the bounded account status lease.
func (svc *AppKeyService) AuthorizeActive(ctx context.Context, keyID uuid.UUID, collectionID *uuid.UUID, required repo.AppKeyAccess, checkAccount bool) (repo.AppKeyOut, error) {
	key, err := svc.repos.AppKeys.GetByID(ctx, keyID)
	if err != nil {
		if ent.IsNotFound(err) {
			return repo.AppKeyOut{}, ErrAppKeyRevoked
		}
		return repo.AppKeyOut{}, err
	}
	if key.RevokedAt != nil {
		return repo.AppKeyOut{}, ErrAppKeyRevoked
	}
	now := svc.now()
	if key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
		return repo.AppKeyOut{}, ErrAppKeyExpired
	}
	if _, err := svc.LoadProfile(ctx, key); err != nil {
		return repo.AppKeyOut{}, err
	}
	if collectionID != nil {
		if err := svc.CollectionAccess(ctx, key, *collectionID, required); err != nil {
			return repo.AppKeyOut{}, err
		}
	}
	if checkAccount {
		if err := svc.CheckAccount(ctx, key.Issuer, key.Subject, false); err != nil {
			return repo.AppKeyOut{}, err
		}
	}
	return key, nil
}
