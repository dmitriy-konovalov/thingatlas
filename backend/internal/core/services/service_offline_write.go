package services

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// ErrOfflineEpochUnavailable reports a hosted deployment without an attached
// independent replay journal.
var ErrOfflineEpochUnavailable = errors.New("offline replay epoch is unavailable")

// ErrOfflineWritePaused reports that restore reconciliation closed writes.
var ErrOfflineWritePaused = errors.New("collection writes are closed until restore reconciliation")

// ErrOfflineEpochClosed reports that the command epoch is not the open server generation.
var ErrOfflineEpochClosed = errors.New("offline replay epoch is closed")

// ErrOfflineSessionUnverified reports that a hosted session ceased to be
// authorized before an upload could commit.
var ErrOfflineSessionUnverified = errors.New("offline session is not verified")

// ErrOfflinePersonalDataConsentRequired reports that repeat personal-data
// consent became required before an upload could commit.
var ErrOfflinePersonalDataConsentRequired = errors.New("personal-data consent is required")

// ErrOfflinePersonalDataConsentUnavailable reports that consent status could
// not be verified before an upload could commit.
var ErrOfflinePersonalDataConsentUnavailable = errors.New("personal-data consent status is unavailable")

func (svc *GroupService) offlineEpochMarkerPath() string {
	return config.ResolveOfflineEpochFile(svc.offlineEpochFile)
}

// OfflineWriteEpoch reports the current replay epoch when this deployment,
// collection restore state and (for self-host) marker file currently permit
// offline writes. A false result is not an error: the snapshot stays readable
// and omits its write basis.
func (svc *GroupService) OfflineWriteEpoch(auth Context, hosted bool) (string, bool, error) {
	if svc.restore != nil && !svc.restore.WritesOpen() {
		return "", false, nil
	}
	state, err := svc.repos.Offline.Current(auth.Context)
	if err != nil {
		return "", false, err
	}
	if state == nil || strings.TrimSpace(state.InstanceEpoch) == "" || !state.ReplayOpen {
		return "", false, nil
	}
	if hosted {
		// Production hosted startup always attaches the independent journal
		// (Cloud.Validate requires its URL and setupMembershipRevocations fails
		// startup on error). The working-database epoch is kept in sync with
		// that journal; reduced in-process harnesses without a journal may use
		// it directly only when production enforcement was not requested.
		if svc.revocations == nil || svc.revocations.journal == nil {
			if svc.offlineRequireJournal {
				return "", false, nil
			}
			return state.InstanceEpoch, true, nil
		}
		journalEpoch, err := svc.revocations.journal.Epoch(auth.Context)
		if err != nil {
			return "", false, err
		}
		if journalEpoch == "" || journalEpoch != state.InstanceEpoch {
			return "", false, nil
		}
		return state.InstanceEpoch, true, nil
	}

	markerPath := svc.offlineEpochMarkerPath()
	if markerPath == "" {
		return "", false, nil
	}
	marker, err := config.ReadOfflineEpochMarker(markerPath)
	if err != nil {
		return "", false, nil
	}
	if !marker.Open || marker.Epoch != state.InstanceEpoch {
		return "", false, nil
	}
	return state.InstanceEpoch, true, nil
}

// OfflineSnapshot builds the collection snapshot for the acting user. When
// offline writes are permitted it includes the write basis and membership
// incarnation; otherwise the same data is returned as a read-only snapshot
// without a write section.
func (svc *GroupService) OfflineSnapshot(auth Context, hosted bool) (repo.OfflineCollectionSnapshot, error) {
	epoch, writeAllowed, err := svc.OfflineWriteEpoch(auth, hosted)
	if err != nil {
		return repo.OfflineCollectionSnapshot{}, err
	}
	if writeAllowed {
		return svc.repos.Entities.OfflineSnapshotWithWrite(auth.Context, auth.GID, auth.UID, epoch)
	}
	return svc.repos.Entities.OfflineSnapshot(auth.Context, auth.GID)
}

// OfflineCommand applies one durable offline domain command when the current
// restore gate, replay epoch, membership and collection access permit it.
func (svc *GroupService) OfflineCommand(
	auth Context,
	hosted bool,
	envelope repo.OfflineCommandEnvelope,
) (repo.OfflineCommandResponse, error) {
	return svc.offlineCommand(auth, hosted, envelope, nil)
}

// OfflineAttachmentUpload accepts one streaming attachment.createFile file
// part. It checks access, session, consent, restore gates and the replay epoch
// before reading the body, stages and verifies the bytes, rechecks those gates
// inside the command transaction before commit, and always cleans the hidden
// staging object before returning.
func (svc *GroupService) OfflineAttachmentUpload(
	auth Context,
	hosted bool,
	envelope repo.OfflineCommandEnvelope,
	content io.Reader,
	maxFileBytes int64,
) (repo.OfflineCommandResponse, error) {
	epoch, err := svc.verifyOfflineAttachmentWrite(auth, hosted, envelope)
	if err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	replay, found, err := svc.repos.Entities.LookupOfflineCommandReceipt(
		auth.Context, auth.GID, auth.UID, envelope, epoch,
		repo.OfflineCommandOptions{ReplayWindow: svc.offlineReplayWindow},
	)
	if err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	if found {
		return replay, nil
	}
	if content == nil {
		return repo.OfflineCommandResponse{}, repo.ErrOfflineUploadIncomplete
	}
	uploadID := uuid.New()
	upload, err := svc.repos.Attachments.StageOfflineUpload(
		auth.Context, auth.GID, uploadID, content, maxFileBytes,
	)
	if err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(auth.Context), 5*time.Second)
		defer cancel()
		_ = svc.repos.Attachments.DiscardOfflineUpload(cleanupCtx, auth.GID, upload)
	}()
	if _, err := svc.verifyOfflineAttachmentWrite(auth, hosted, envelope); err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	return svc.offlineCommand(auth, hosted, envelope, &upload)
}

func (svc *GroupService) verifyOfflineAttachmentWrite(
	auth Context,
	hosted bool,
	envelope repo.OfflineCommandEnvelope,
) (string, error) {
	if err := svc.recheckOfflineAttachmentAccess(auth, hosted); err != nil {
		return "", err
	}
	if svc.restore != nil && !svc.restore.WritesOpen() {
		return "", ErrOfflineWritePaused
	}
	epoch, writable, err := svc.OfflineWriteEpoch(auth, hosted)
	if err != nil {
		return "", err
	}
	if !writable || envelope.InstanceEpoch != epoch {
		return "", ErrOfflineEpochClosed
	}
	return epoch, nil
}

func (svc *GroupService) recheckOfflineAttachmentAccess(auth Context, hosted bool) error {
	if hosted && auth.HostedSessionID != uuid.Nil {
		if svc.hostedSessions == nil {
			return ErrOfflineSessionUnverified
		}
		if err := svc.hostedSessions.Authorize(auth.Context, auth.HostedSessionID); err != nil {
			return ErrOfflineSessionUnverified
		}
	}
	if hosted && svc.personalDataConsent != nil {
		if consent := svc.personalDataConsent(); consent != nil &&
			auth.User != nil && auth.User.OidcIssuer != nil && auth.User.OidcSubject != nil &&
			*auth.User.OidcIssuer != "" && *auth.User.OidcSubject != "" {
			status, err := consent.Status(auth.Context, *auth.User.OidcIssuer, *auth.User.OidcSubject)
			if err != nil {
				return ErrOfflinePersonalDataConsentUnavailable
			}
			if status.Restricted {
				return ErrOfflinePersonalDataConsentRequired
			}
		}
	}
	if err := svc.OfflineCollectionAccess(auth, auth.GID, hosted); err != nil {
		return err
	}
	if hosted && svc.restore != nil {
		if !svc.restore.WritesOpen() {
			return ErrOfflineWritePaused
		}
		allowed, err := svc.restore.FilesAllowed(auth.Context, auth.GID)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrOfflineWritePaused
		}
	}
	return nil
}

func (svc *GroupService) offlineCommand(
	auth Context,
	hosted bool,
	envelope repo.OfflineCommandEnvelope,
	upload *repo.OfflineUploadStaging,
) (repo.OfflineCommandResponse, error) {
	if svc.restore != nil && !svc.restore.WritesOpen() {
		return repo.OfflineCommandResponse{}, ErrOfflineWritePaused
	}
	epoch, writable, err := svc.OfflineWriteEpoch(auth, hosted)
	if err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	if !writable || envelope.InstanceEpoch != epoch {
		return repo.OfflineCommandResponse{}, ErrOfflineEpochClosed
	}
	ctx := auth.Context
	if ctx == nil {
		ctx = context.Background()
	}
	user := auth.User
	if user == nil {
		user = UseUserCtx(ctx)
	}
	appKeyID := auth.AppKeyID
	if appKeyID == uuid.Nil {
		if key := UseAppKeyCtx(ctx); key != nil {
			appKeyID = key.ID
		}
	}
	ctx = withHistoryActorSource(ctx, user, appKeyID, repo.HistorySourceOffline)
	return svc.repos.Entities.ExecuteOfflineCommand(
		ctx,
		auth.GID,
		auth.UID,
		envelope,
		epoch,
		repo.OfflineCommandOptions{
			AutoIncrementAssetID: svc.autoIncrementAssetID,
			ReplayWindow:         svc.offlineReplayWindow,
			Upload:               upload,
		},
	)
}

// RotateOfflineReplayEpoch durably records a fresh hosted replay epoch in the
// independent journal and synchronizes the working-database mirror. Repeating
// the same operation ID returns the original epoch.
func (svc *GroupService) RotateOfflineReplayEpoch(ctx context.Context, operationID uuid.UUID) (string, time.Time, error) {
	if svc.revocations == nil || svc.revocations.journal == nil {
		return "", time.Time{}, ErrOfflineEpochUnavailable
	}
	epoch, rotatedAt, err := svc.revocations.journal.RotateEpoch(ctx, operationID)
	if err != nil {
		return "", time.Time{}, err
	}
	if err := svc.repos.Offline.SyncEpochWithOperationID(ctx, epoch, operationID); err != nil {
		return "", time.Time{}, err
	}
	return epoch, rotatedAt, nil
}
