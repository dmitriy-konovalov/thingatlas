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
)

// HostedAccountDeletionRequest is one operator step in an account deletion.
// IdentityDeleted reports that the operator has already removed the external
// identity; without it the core only prepares the collections and stops.
type HostedAccountDeletionRequest struct {
	OperationID     uuid.UUID
	Issuer          string
	Subject         string
	IdentityDeleted bool
}

// DeleteHostedIdentityAccount closes every collection the identity owns,
// cancels unfinished preparations and blocks new owned collections. Once all
// collections are gone and the operator confirms the external identity was
// removed, it ends sessions and deletes the local profile and memberships.
// Another person's collection and its memberships are not touched.
func (svc *GroupService) DeleteHostedIdentityAccount(ctx context.Context, in HostedAccountDeletionRequest) (repo.AccountDeletionOut, error) {
	in.Issuer = strings.TrimSpace(in.Issuer)
	in.Subject = strings.TrimSpace(in.Subject)
	if in.OperationID == uuid.Nil || !validIssuer(in.Issuer) || in.Subject == "" {
		return repo.AccountDeletionOut{}, repo.ErrPreparationIdentity
	}
	now := time.Now().UTC()
	record, err := svc.repos.Commercial.RecordAccountDeletionRequest(
		ctx, in.OperationID, in.Issuer, in.Subject, now,
	)
	if err != nil {
		return repo.AccountDeletionOut{}, err
	}
	if record.Status == repo.AccountDeletionCompleted {
		return record, nil
	}

	if err := svc.prepareAccountDeletionCollections(ctx, in.Issuer, in.Subject); err != nil {
		return svc.accountDeletionFailure(ctx, in.OperationID, err)
	}

	owned, err := svc.repos.Commercial.OwnedCollectionIDsForIdentity(ctx, in.Issuer, in.Subject)
	if err != nil {
		return svc.accountDeletionFailure(ctx, in.OperationID, err)
	}
	if len(owned) > 0 {
		if in.IdentityDeleted {
			return record, repo.ErrAccountDeletionOrder
		}
		if err := svc.repos.Commercial.SetAccountDeletionStatus(ctx, in.OperationID, repo.AccountDeletionCollectionsPending); err != nil {
			return repo.AccountDeletionOut{}, err
		}
		record.Status = repo.AccountDeletionCollectionsPending
		return record, nil
	}

	if !in.IdentityDeleted {
		if err := svc.repos.Commercial.SetAccountDeletionStatus(ctx, in.OperationID, repo.AccountDeletionIdentityPending); err != nil {
			return repo.AccountDeletionOut{}, err
		}
		record.Status = repo.AccountDeletionIdentityPending
		return record, nil
	}

	if err := svc.repos.Commercial.MarkAccountDeletionIdentityDeleted(ctx, in.OperationID, now); err != nil {
		return repo.AccountDeletionOut{}, err
	}
	profile, err := svc.repos.Users.GetOneOIDC(ctx, in.Issuer, in.Subject)
	if err != nil && !ent.IsNotFound(err) {
		return svc.accountDeletionFailure(ctx, in.OperationID, err)
	}
	if err == nil {
		// End every issued session and credential before the profile row is
		// gone, so a retry cannot leave a usable token behind.
		if svc.hostedSessions != nil {
			if err := svc.hostedSessions.RevokeByUser(ctx, profile.ID, "account_deleted"); err != nil {
				return svc.accountDeletionFailure(ctx, in.OperationID, err)
			}
		}
		if _, err := svc.repos.AuthTokens.DeleteAllByUser(ctx, profile.ID); err != nil {
			return svc.accountDeletionFailure(ctx, in.OperationID, err)
		}
		if err := svc.repos.Users.Delete(ctx, profile.ID); err != nil {
			return svc.accountDeletionFailure(ctx, in.OperationID, err)
		}
	}
	if err := svc.repos.Commercial.MarkAccountDeletionCompleted(ctx, in.OperationID, time.Now().UTC()); err != nil {
		return repo.AccountDeletionOut{}, err
	}
	record, err = svc.repos.Commercial.AccountDeletionByOperation(ctx, in.OperationID)
	if err != nil {
		return repo.AccountDeletionOut{}, err
	}
	oplog.Info(ctx, oplog.EventHostedAccountDeletion).Str("code", "completed").
		Str("operation_id", in.OperationID.String()).
		Msg("hosted account deletion completed")
	return record, nil
}

// prepareAccountDeletionCollections releases unfinished reservations and
// starts a normal closure for every owned collection that is not already
// closing. An existing export window is never shortened.
func (svc *GroupService) prepareAccountDeletionCollections(ctx context.Context, issuer, subject string) error {
	preparations, err := svc.repos.Commercial.PendingPreparationIDsForIdentity(ctx, issuer, subject)
	if err != nil {
		return err
	}
	for _, id := range preparations {
		if err := svc.CancelHostedPreparation(ctx, id); err != nil &&
			!errors.Is(err, repo.ErrPreparationNotPending) && !ent.IsNotFound(err) {
			return err
		}
	}

	owned, err := svc.repos.Commercial.OwnedCollectionIDsForIdentity(ctx, issuer, subject)
	if err != nil {
		return err
	}
	for _, id := range owned {
		current, err := svc.repos.Groups.GroupByID(ctx, id)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return err
		}
		if current.DeletionConfirmedAt != nil {
			continue
		}
		if current.Closure != nil && current.Closure.State == repo.ClosureOpen {
			continue
		}
		revision := int64(1)
		if current.Closure != nil && current.Closure.Revision >= revision {
			revision = current.Closure.Revision + 1
		}
		// The request itself never shortens an existing window; a missing or
		// cancelled closure starts the ordinary thirty-day window now.
		if _, err := svc.SetHostedClosure(ctx, id, revision, time.Now().UTC()); err != nil {
			if errors.Is(err, repo.ErrClosureWindowEnded) || errors.Is(err, repo.ErrClosureConflict) {
				continue
			}
			return err
		}
	}
	return nil
}

func (svc *GroupService) accountDeletionFailure(ctx context.Context, operationID uuid.UUID, failure error) (repo.AccountDeletionOut, error) {
	_ = svc.repos.Commercial.RecordAccountDeletionFailure(ctx, operationID, failure)
	record, err := svc.repos.Commercial.AccountDeletionByOperation(ctx, operationID)
	if err != nil {
		return repo.AccountDeletionOut{}, failure
	}
	return record, failure
}
