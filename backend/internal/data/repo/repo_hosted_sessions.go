package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authtokens"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/hostedlogoutreceipt"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/hostedsession"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

// HostedSessionRepository stores application sessions that are bound to a
// validated hosted identity (issuer, subject) and the provider's browser
// session identifier. Provider credentials are server-held secrets; callers
// must never include them in logs or responses.
type HostedSessionRepository struct {
	db *ent.Client
}

type HostedSessionCreate struct {
	UserID          uuid.UUID
	Issuer          string
	Subject         string
	SID             string
	AccessToken     string
	IDToken         string
	RefreshToken    string
	AccessExpiresAt time.Time
	LeaseUntil      time.Time
	LeaseCheckedAt  time.Time
}

type HostedSessionOut struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	Issuer          string
	Subject         string
	SID             string
	AccessToken     string
	IDToken         string
	RefreshToken    string
	AccessExpiresAt time.Time
	LeaseUntil      time.Time
	LeaseCheckedAt  time.Time
	RevokedAt       *time.Time
	RevokedReason   string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func mapHostedSession(s *ent.HostedSession) HostedSessionOut {
	return HostedSessionOut{
		ID:              s.ID,
		UserID:          s.UserID,
		Issuer:          s.Issuer,
		Subject:         s.Subject,
		SID:             s.Sid,
		AccessToken:     s.AccessToken,
		IDToken:         s.IDToken,
		RefreshToken:    s.RefreshToken,
		AccessExpiresAt: s.AccessExpiresAt,
		LeaseUntil:      s.LeaseUntil,
		LeaseCheckedAt:  s.LeaseCheckedAt,
		RevokedAt:       s.RevokedAt,
		RevokedReason:   derefString(s.RevokedReason),
		CreatedAt:       s.CreatedAt,
		UpdatedAt:       s.UpdatedAt,
	}
}

func (r *HostedSessionRepository) Create(ctx context.Context, in HostedSessionCreate) (HostedSessionOut, error) {
	s, err := r.db.HostedSession.Create().
		SetUserID(in.UserID).
		SetIssuer(in.Issuer).
		SetSubject(in.Subject).
		SetSid(in.SID).
		SetAccessToken(in.AccessToken).
		SetIDToken(in.IDToken).
		SetRefreshToken(in.RefreshToken).
		SetAccessExpiresAt(in.AccessExpiresAt).
		SetLeaseUntil(in.LeaseUntil).
		SetLeaseCheckedAt(in.LeaseCheckedAt).
		Save(ctx)
	if err != nil {
		return HostedSessionOut{}, err
	}
	return mapHostedSession(s), nil
}

func (r *HostedSessionRepository) Get(ctx context.Context, id uuid.UUID) (HostedSessionOut, error) {
	s, err := r.db.HostedSession.Get(ctx, id)
	if err != nil {
		return HostedSessionOut{}, err
	}
	return mapHostedSession(s), nil
}

// ListBySID returns every local session bound to one provider browser session.
// A repeat sign-in that reuses the provider's SSO session can create more than
// one local session with the same sid, so all of them end together.
func (r *HostedSessionRepository) ListBySID(ctx context.Context, issuer, sid string) ([]HostedSessionOut, error) {
	rows, err := r.db.HostedSession.Query().
		Where(
			hostedsession.Issuer(issuer),
			hostedsession.Sid(sid),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostedSessionOut, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapHostedSession(row))
	}
	return out, nil
}

func (r *HostedSessionRepository) ListBySubject(ctx context.Context, issuer, subject string) ([]HostedSessionOut, error) {
	rows, err := r.db.HostedSession.Query().
		Where(
			hostedsession.Issuer(issuer),
			hostedsession.Subject(subject),
		).
		Order(ent.Asc(hostedsession.FieldCreatedAt), ent.Asc(hostedsession.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostedSessionOut, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapHostedSession(row))
	}
	return out, nil
}

// SetLease records a successful authorization check. The guard on
// lease_checked_at discards a late response that started before a newer check:
// only the latest check may extend the deadline.
func (r *HostedSessionRepository) SetLease(ctx context.Context, id uuid.UUID, checkedAt, until time.Time) (bool, error) {
	updated, err := r.db.HostedSession.Update().
		Where(
			hostedsession.ID(id),
			hostedsession.RevokedAtIsNil(),
			hostedsession.LeaseCheckedAtLTE(checkedAt),
		).
		SetLeaseCheckedAt(checkedAt).
		SetLeaseUntil(until).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return updated > 0, nil
}

// UpdateTokens stores a refreshed provider credential set. The session must
// still be live; a token refresh racing with logout must not revive it.
func (r *HostedSessionRepository) UpdateTokens(ctx context.Context, id uuid.UUID, accessToken, idToken, refreshToken string, accessExpiresAt time.Time) (bool, error) {
	updated, err := r.db.HostedSession.Update().
		Where(
			hostedsession.ID(id),
			hostedsession.RevokedAtIsNil(),
		).
		SetAccessToken(accessToken).
		SetIDToken(idToken).
		SetRefreshToken(refreshToken).
		SetAccessExpiresAt(accessExpiresAt).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return updated > 0, nil
}

// ShortenLease forces a fresh authorization check before the next access
// without revoking the session. It is used when a subject-wide notification
// cannot be ordered against a same-second local session.
func (r *HostedSessionRepository) ShortenLease(ctx context.Context, id uuid.UUID, until time.Time) error {
	_, err := r.db.HostedSession.Update().
		Where(
			hostedsession.ID(id),
			hostedsession.RevokedAtIsNil(),
		).
		SetLeaseUntil(until).
		Save(ctx)
	return err
}

// Revoke marks one session revoked and returns whether this call changed it.
// The session row stays for duplicate-notification and ordering decisions;
// its token rows are deleted separately by the caller.
func (r *HostedSessionRepository) Revoke(ctx context.Context, id uuid.UUID, reason string, at time.Time) (bool, error) {
	updated, err := r.db.HostedSession.Update().
		Where(
			hostedsession.ID(id),
			hostedsession.RevokedAtIsNil(),
		).
		SetRevokedAt(at).
		SetRevokedReason(reason).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return updated > 0, nil
}

func (r *HostedSessionRepository) RevokeBySID(ctx context.Context, issuer, sid, subject, reason string, at time.Time) ([]uuid.UUID, error) {
	query := r.db.HostedSession.Query().
		Where(
			hostedsession.Issuer(issuer),
			hostedsession.Sid(sid),
			hostedsession.RevokedAtIsNil(),
		)
	if subject != "" {
		query = query.Where(hostedsession.Subject(subject))
	}
	rows, err := query.
		Select(hostedsession.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	_, err = r.db.HostedSession.Update().
		Where(hostedsession.IDIn(ids...), hostedsession.RevokedAtIsNil()).
		SetRevokedAt(at).
		SetRevokedReason(reason).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *HostedSessionRepository) RevokeByUser(ctx context.Context, userID uuid.UUID, reason string, at time.Time) ([]uuid.UUID, error) {
	rows, err := r.db.HostedSession.Query().
		Where(
			hostedsession.UserID(userID),
			hostedsession.RevokedAtIsNil(),
		).
		Select(hostedsession.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	_, err = r.db.HostedSession.Update().
		Where(hostedsession.IDIn(ids...), hostedsession.RevokedAtIsNil()).
		SetRevokedAt(at).
		SetRevokedReason(reason).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// RevokeBySubjectBefore revokes sessions created strictly before cutoff. The
// strict comparison keeps a newer provider session created in the same second
// as the revocation event alive; the caller shortens those sessions' leases
// instead, so the next access rechecks current status.
func (r *HostedSessionRepository) RevokeBySubjectBefore(ctx context.Context, issuer, subject, reason string, cutoff time.Time, at time.Time) ([]uuid.UUID, error) {
	rows, err := r.db.HostedSession.Query().
		Where(
			hostedsession.Issuer(issuer),
			hostedsession.Subject(subject),
			hostedsession.RevokedAtIsNil(),
			hostedsession.CreatedAtLT(cutoff),
		).
		Select(hostedsession.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	_, err = r.db.HostedSession.Update().
		Where(hostedsession.IDIn(ids...), hostedsession.RevokedAtIsNil()).
		SetRevokedAt(at).
		SetRevokedReason(reason).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// ShortenLeasesBySubject forces a fresh check for live sessions in the
// same-second window where a subject-wide notification's ordering is
// ambiguous.
func (r *HostedSessionRepository) ShortenLeasesBySubject(ctx context.Context, issuer, subject string, from, to time.Time, until time.Time) error {
	_, err := r.db.HostedSession.Update().
		Where(
			hostedsession.Issuer(issuer),
			hostedsession.Subject(subject),
			hostedsession.RevokedAtIsNil(),
			hostedsession.CreatedAtGTE(from),
			hostedsession.CreatedAtLT(to),
		).
		SetLeaseUntil(until).
		Save(ctx)
	return err
}

// RecordLogoutJTI stores a validated logout token identifier. It returns false
// when the same (issuer, jti) was already delivered.
func (r *HostedSessionRepository) RecordLogoutJTI(ctx context.Context, issuer, jti string) (bool, error) {
	_, err := r.db.HostedLogoutReceipt.Create().
		SetIssuer(issuer).
		SetJti(jti).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			var existing *ent.HostedLogoutReceipt
			existing, err = r.db.HostedLogoutReceipt.Query().
				Where(
					hostedlogoutreceipt.Issuer(issuer),
					hostedlogoutreceipt.Jti(jti),
				).
				Only(ctx)
			if err == nil && existing != nil {
				return false, nil
			}
		}
		return false, err
	}
	return true, nil
}

// GetByRawToken resolves the hosted session referenced by an unhashed session
// token. It returns ent.NotFoundError for local or self-hosted sessions.
func (r *HostedSessionRepository) GetByRawToken(ctx context.Context, rawToken string) (HostedSessionOut, error) {
	token, err := r.db.AuthTokens.Query().
		Where(authtokens.Token(hasher.HashToken(rawToken))).
		Select(authtokens.FieldSessionID).
		Only(ctx)
	if err != nil {
		return HostedSessionOut{}, err
	}
	if token.SessionID == nil || *token.SessionID == uuid.Nil {
		return HostedSessionOut{}, &ent.NotFoundError{}
	}
	return r.Get(ctx, *token.SessionID)
}

func (r *HostedSessionRepository) DeleteAll(ctx context.Context) (int, error) {
	return r.db.HostedSession.Delete().Exec(ctx)
}

// DeleteAllLogoutReceipts forgets delivered back-channel logout identifiers. A
// restore keeps the journal and the working copy independent, so a receipt
// recorded before the backup must not suppress a later delivery of the same
// logout token: the provider may resend it, and the restored copy has not
// applied it.
func (r *HostedSessionRepository) DeleteAllLogoutReceipts(ctx context.Context) (int, error) {
	return r.db.HostedLogoutReceipt.Delete().Exec(ctx)
}
