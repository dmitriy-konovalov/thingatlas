package services

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

// ErrNotGroupOwner is returned when a member of a collection attempts an action
// reserved for the collection's owner.
var ErrNotGroupOwner = errors.New("only the owner of this collection can perform this action")

// MCPCollection is the projection exposed by the hosted MCP list_collections
// tool. It intentionally carries only the collection identifier, name, the
// access fixed on the App key and the access currently effective at read time.
type MCPCollection struct {
	CollectionID    uuid.UUID         `json:"collectionId"`
	Name            string            `json:"name"`
	GrantedAccess   repo.AppKeyAccess `json:"grantedAccess"`
	EffectiveAccess repo.AppKeyAccess `json:"effectiveAccess"`
}

type GroupService struct {
	repos                 *repo.AllRepos
	revocations           *membershipRevocations
	hostedSessions        *HostedSessionService
	restore               *RestoreService
	personalDataConsent   func() *PersonalDataConsentService
	offlineEpochFile      string
	offlineRequireJournal bool
	autoIncrementAssetID  bool
	offlineReplayWindow   time.Duration
}

// requireOwner asserts the acting user owns the collection identified by
// ctx.GID. The mwGroupOwner route middleware is the first line of defense; this
// is the backstop, so an admin action wired onto ordinary member middleware
// can't silently reintroduce the bypass.
func (svc *GroupService) requireOwner(ctx Context) error {
	isOwner, err := svc.repos.Groups.IsOwnerOf(ctx.Context, ctx.UID, ctx.GID)
	if err != nil {
		return err
	}

	if !isOwner {
		return validate.NewRequestError(ErrNotGroupOwner, http.StatusForbidden)
	}

	return nil
}

// GetAllGroups returns the collections the user may currently access. When a
// revocation journal is active, the repository's direct membership read is
// trimmed to the verified snapshot the middleware placed in the context, so a
// stale session cannot list a collection whose membership was revoked.
func (svc *GroupService) GetAllGroups(ctx Context) ([]repo.Group, error) {
	groups, err := svc.repos.Groups.GetAllGroups(ctx, ctx.UID)
	if err != nil {
		return nil, err
	}
	if svc.HasMembershipJournal() {
		groups = slices.DeleteFunc(groups, func(group repo.Group) bool {
			return !slices.Contains(ctx.User.GroupIDs, group.ID)
		})
	}
	if key := UseAppKeyCtx(ctx); key != nil {
		// App keys see only collections in their fixed permission set to which
		// the owner currently retains ordinary access.
		accessible := make([]repo.Group, 0, len(groups))
		for _, group := range groups {
			if _, permitted := key.Permissions[group.ID]; !permitted {
				continue
			}
			usable, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx, ctx.UID, group.ID)
			if err != nil {
				return nil, err
			}
			if usable {
				accessible = append(accessible, group)
			}
		}
		groups = accessible
	}
	return groups, nil
}

// MCPCollections projects the App key's immutable collection permissions into
// the hosted MCP collection list. It starts from the key permission set and
// applies verified membership/journal, collection isolation, ordinary hosted
// access and HostedMemberCanUseCollection at read time. Collections that fail
// are omitted; any failed permission check is returned so the caller can answer
// permissions_unavailable instead of returning an empty list. While writes are
// closed by the restore gate, a granted write projects as effective read.
func (svc *GroupService) MCPCollections(ctx Context) ([]MCPCollection, error) {
	key := UseAppKeyCtx(ctx)
	if key == nil {
		return nil, ErrAppKeyForbidden
	}
	writesOpen := true
	if svc.restore != nil {
		writesOpen = svc.restore.WritesOpen()
	}
	permissions := make([]repo.AppKeyCollectionOut, 0, len(key.Permissions))
	for id, access := range key.Permissions {
		permissions = append(permissions, repo.AppKeyCollectionOut{CollectionID: id, Access: access})
	}
	slices.SortFunc(permissions, func(a, b repo.AppKeyCollectionOut) int {
		return strings.Compare(a.CollectionID.String(), b.CollectionID.String())
	})
	collections := make([]MCPCollection, 0, len(permissions))
	for _, permission := range permissions {
		var projected *MCPCollection
		err := svc.ReadVerifiedCollection(ctx.Context, permission.CollectionID, func() error {
			usable, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx.Context, ctx.UID, permission.CollectionID)
			if err != nil {
				return err
			}
			if !usable {
				return nil
			}
			group, err := svc.repos.Groups.GroupByID(ctx.Context, permission.CollectionID)
			if err != nil {
				if ent.IsNotFound(err) {
					return nil
				}
				return err
			}
			effective := permission.Access
			if effective == repo.AppKeyAccessWrite && !writesOpen {
				effective = repo.AppKeyAccessRead
			}
			projected = &MCPCollection{
				CollectionID:    permission.CollectionID,
				Name:            group.Name,
				GrantedAccess:   permission.Access,
				EffectiveAccess: effective,
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if projected != nil {
			collections = append(collections, *projected)
		}
	}
	return collections, nil
}

func (svc *GroupService) UpdateGroup(ctx Context, data repo.GroupUpdate) (repo.Group, error) {
	if err := svc.requireOwner(ctx); err != nil {
		return repo.Group{}, err
	}

	if data.Name == "" {
		return repo.Group{}, errors.New("group name cannot be empty")
	}

	if data.Currency == "" {
		return repo.Group{}, errors.New("currency cannot be empty")
	}

	// An omitted legacyLabelOrigins keeps the stored list, while an explicit
	// empty array clears it. Omitted labelSettings fields are left untouched
	// by the repository's single atomic update so older clients never reset
	// label composition and concurrent field updates do not overwrite each other.
	if data.LegacyLabelOrigins == nil {
		existing, err := svc.repos.Groups.GroupByID(ctx.Context, ctx.GID)
		if err != nil {
			return repo.Group{}, err
		}
		data.LegacyLabelOrigins = existing.LegacyLabelOrigins
	}
	origins, err := normalizeLegacyLabelOrigins(data.LegacyLabelOrigins)
	if err != nil {
		return repo.Group{}, err
	}
	data.LegacyLabelOrigins = origins

	return svc.repos.Groups.GroupUpdate(ctx.Context, ctx.GID, data)
}

func (svc *GroupService) CreateGroup(ctx Context, name string) (repo.Group, error) {
	if name == "" {
		return repo.Group{}, errors.New("group name cannot be empty")
	}

	if ctx.UID == uuid.Nil {
		return repo.Group{}, errors.New("user ID cannot be empty when creating a group")
	}

	group, err := svc.repos.Groups.GroupCreate(ctx.Context, name, ctx.UID)
	if err != nil {
		return repo.Group{}, err
	}

	// Unlike registration, this path doesn't seed default locations/tags, so
	// nothing would lazily create the entity types — leaving the collection
	// unable to create items or locations until a type was added by hand.
	if err := ensureDefaultEntityTypes(ctx.Context, svc.repos, group.ID); err != nil {
		return repo.Group{}, err
	}

	return group, nil
}

func (svc *GroupService) DeleteGroup(ctx Context) error {
	if err := svc.requireOwner(ctx); err != nil {
		return err
	}

	return svc.repos.Groups.GroupDelete(ctx.Context, ctx.GID)
}

func (svc *GroupService) NewInvitation(ctx Context, uses int, expiresAt time.Time) (repo.GroupInvitation, string, error) {
	if err := svc.requireOwner(ctx); err != nil {
		return repo.GroupInvitation{}, "", err
	}

	allowed, err := svc.repos.Groups.InvitationCreationAllowed(ctx.Context, ctx.GID)
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	if !allowed {
		return repo.GroupInvitation{}, "", validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
	}

	token := hasher.GenerateToken()

	invitation, err := svc.repos.Groups.InvitationCreate(ctx, ctx.GID, repo.GroupInvitationCreate{
		Token:     token.Hash,
		Uses:      uses,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}

	return invitation, token.Raw, nil
}

func (svc *GroupService) RemoveMember(ctx Context, userID uuid.UUID) error {
	if err := svc.requireOwner(ctx); err != nil {
		return err
	}

	if userID == uuid.Nil {
		return errors.New("user ID cannot be empty")
	}

	err := svc.repos.Groups.RemoveMember(ctx.Context, ctx.GID, userID)
	if err != nil {
		return err
	}

	// If the removed group was the user's default group, reassign to another group
	removedUser, err := svc.repos.Users.GetOneID(ctx.Context, userID)
	if err != nil {
		return err
	}

	if removedUser.DefaultGroupID == ctx.GID {
		// Find another group the user is still a member of
		var newDefaultGroupID uuid.UUID
		for _, gid := range removedUser.GroupIDs {
			if gid != ctx.GID {
				newDefaultGroupID = gid
				break
			}
		}
		// Update to another group, or uuid.Nil if the user has no remaining groups
		if err := svc.repos.Users.UpdateDefaultGroup(ctx.Context, userID, newDefaultGroupID); err != nil {
			return err
		}
	}

	return nil
}

func (svc *GroupService) DeleteInvitation(ctx Context, id uuid.UUID) error {
	if err := svc.requireOwner(ctx); err != nil {
		return err
	}
	if err := svc.CheckVerifiedCollection(ctx.Context, ctx.GID); err != nil {
		return err
	}

	if svc.revocations != nil {
		// Confirm the invitation belongs to this collection before recording
		// its revocation, and journal the revocation before the working copy
		// stops accepting the link.
		if _, err := svc.repos.Groups.InvitationGroup(ctx.Context, ctx.GID, id); err != nil {
			return err
		}
		return svc.recordInvitationRevocation(ctx.Context, ctx.GID, id)
	}
	return svc.repos.Groups.InvitationDelete(ctx.Context, ctx.GID, id)
}

func (svc *GroupService) AcceptInvitation(ctx Context, token string, hosted bool) (repo.Group, error) {
	hashedToken := hasher.HashToken(token)
	var issuer, subject, email string
	if ctx.User != nil {
		if ctx.User.OidcIssuer != nil {
			issuer = *ctx.User.OidcIssuer
		}
		if ctx.User.OidcSubject != nil {
			subject = *ctx.User.OidcSubject
		}
		email = ctx.User.Email
	}
	acceptance := repo.InvitationAcceptance{
		Token:      hashedToken,
		UserID:     ctx.UID,
		Issuer:     issuer,
		Subject:    subject,
		Email:      email,
		FreshEmail: false,
		Hosted:     hosted,
		Now:        time.Now(),
	}
	return svc.acceptInvitationUse(ctx, acceptance, repo.InvitationPurposeMember, func(repo.GroupInvitation, bool) (repo.Group, error) {
		return svc.repos.Groups.InvitationAccept(ctx.Context, hashedToken, ctx.UID, issuer, subject, email, false, hosted)
	})
}
