package services

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

var (
	// ErrOfflineFileUnavailable marks a file that is not a downloadable
	// blob-backed attachment of the requested collection (missing, external
	// link, removed, or blocked by the restore file gate).
	ErrOfflineFileUnavailable = errors.New("offline file is unavailable")
	// ErrOfflineCollectionAccessLost is the final refusal of the offline PWA
	// contract: membership is absent, the collection is deleted, or the
	// explicit collection ID is unknown or inaccessible.
	ErrOfflineCollectionAccessLost = errors.New("collection access is unavailable")
	// ErrOfflineCollectionSuspended is a temporary refusal while ordinary
	// hosted access is paused or the collection is closing.
	ErrOfflineCollectionSuspended = errors.New("collection access is temporarily suspended")
	// ErrOfflineCollectionUnavailable is an unknown/unavailable outcome, such
	// as an instance restore that has not been prepared yet.
	ErrOfflineCollectionUnavailable = errors.New("collection access is temporarily unavailable")
)

// OfflineFile resolves one file ID listed in the collection snapshot metadata.
// External links are metadata only and are never redirected or fetched by the
// offline file route; thumbnails and originals are both returned.
func (svc *EntityService) OfflineFile(ctx context.Context, gid, fileID uuid.UUID) (*ent.Attachment, error) {
	att, err := svc.repo.Attachments.Get(ctx, gid, fileID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrOfflineFileUnavailable
		}
		return nil, err
	}
	if att.Type == attachment.TypeThumbnail {
		if att.Path == "" || att.MimeType == "" {
			return nil, ErrOfflineFileUnavailable
		}
		return att, nil
	}
	if att.MimeType == repo.MimeTypeLinkURL || att.Path == "" {
		return nil, ErrOfflineFileUnavailable
	}
	return att, nil
}

// OfflineCollectionAccess applies the ordinary-access rules of the offline PWA
// contract to one explicit collection. hosted enables the hosted membership,
// restore preparation and commercial/lifecycle checks; self-hosted collections
// only require current membership. Database errors are returned unwrapped so
// the caller can classify them as an unknown/unavailable outcome instead of a
// refusal.
func (svc *GroupService) OfflineCollectionAccess(auth Context, collectionID uuid.UUID, hosted bool) error {
	accessible, err := svc.repos.Groups.OfflineCollectionAccessibleMember(auth, collectionID, auth.UID)
	if err != nil {
		return err
	}
	if !accessible {
		return ErrOfflineCollectionAccessLost
	}
	if !hosted {
		return nil
	}

	if svc.restore != nil {
		run, found, err := svc.restore.Status(auth)
		if err != nil {
			return err
		}
		if found && run.PreparedAt == nil {
			return ErrOfflineCollectionUnavailable
		}
	}
	usable, err := svc.repos.Groups.HostedCollectionUsable(auth, collectionID)
	if err != nil {
		return err
	}
	if !usable {
		return ErrOfflineCollectionSuspended
	}
	return nil
}
