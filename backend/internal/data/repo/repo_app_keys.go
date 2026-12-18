package repo

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/appkey"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/appkeycollection"
)

// AppKeyAccess is the immutable collection permission fixed at App-key
// issuance. Write includes read.
type AppKeyAccess string

const (
	AppKeyAccessRead  AppKeyAccess = "read"
	AppKeyAccessWrite AppKeyAccess = "write"
)

// Allows reports whether this permission grants the required level.
func (a AppKeyAccess) Allows(required AppKeyAccess) bool {
	if a == AppKeyAccessWrite {
		return true
	}
	return a == AppKeyAccessRead && required == AppKeyAccessRead
}

type AppKeyCollectionOut struct {
	CollectionID uuid.UUID    `json:"collectionId"`
	Access       AppKeyAccess `json:"access"       enums:"read,write"`
}

type AppKeyCollectionCreate struct {
	CollectionID uuid.UUID    `json:"collectionId"`
	Access       AppKeyAccess `json:"access"       enums:"read,write"`
}

// AppKeyOut is the metadata of a hosted App key. The raw secret is never
// included here; only creation returns AppKeyCreatedOut with a token.
type AppKeyOut struct {
	ID            uuid.UUID             `json:"id"`
	UserID        uuid.UUID             `json:"userId"`
	Name          string                `json:"name"`
	CreatedAt     time.Time             `json:"createdAt"`
	ExpiresAt     *time.Time            `json:"expiresAt"   extensions:"x-nullable"`
	LastUsedAt    *time.Time            `json:"lastUsedAt"  extensions:"x-nullable"`
	Collections   []AppKeyCollectionOut `json:"collections"`
	Issuer        string                `json:"-"`
	Subject       string                `json:"-"`
	RevokedAt     *time.Time            `json:"-"`
	RevokedReason string                `json:"-"`
}

type AppKeyCreatedOut struct {
	AppKeyOut
	Token string `json:"token"`
}

type AppKeyCreate struct {
	UserID      uuid.UUID
	Issuer      string
	Subject     string
	Name        string
	TokenHash   []byte
	ExpiresAt   *time.Time
	Collections []AppKeyCollectionCreate
}

type AppKeyRepository struct {
	db *ent.Client
}

func NewAppKeyRepository(db *ent.Client) *AppKeyRepository {
	return &AppKeyRepository{db: db}
}

func mapAppKey(k *ent.AppKey) AppKeyOut {
	collections := make([]AppKeyCollectionOut, 0, len(k.Edges.Collections))
	for _, c := range k.Edges.Collections {
		collections = append(collections, AppKeyCollectionOut{
			CollectionID: c.GroupID,
			Access:       AppKeyAccess(c.Access),
		})
	}
	sort.Slice(collections, func(i, j int) bool {
		return collections[i].CollectionID.String() < collections[j].CollectionID.String()
	})
	return AppKeyOut{
		ID:            k.ID,
		UserID:        k.UserID,
		Name:          k.Name,
		CreatedAt:     k.CreatedAt,
		ExpiresAt:     k.ExpiresAt,
		LastUsedAt:    k.LastUsedAt,
		Collections:   collections,
		Issuer:        k.Issuer,
		Subject:       k.Subject,
		RevokedAt:     k.RevokedAt,
		RevokedReason: derefString(k.RevokedReason),
	}
}

// Create stores the key metadata, its hashed secret and the fixed collection
// permissions in one transaction. A failed insert leaves no partial key.
func (r *AppKeyRepository) Create(ctx context.Context, in AppKeyCreate) (AppKeyOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return AppKeyOut{}, err
	}
	defer func() { _ = tx.Rollback() }()

	create := tx.AppKey.Create().
		SetUserID(in.UserID).
		SetIssuer(in.Issuer).
		SetSubject(in.Subject).
		SetName(in.Name).
		SetToken(in.TokenHash)
	if in.ExpiresAt != nil {
		create.SetExpiresAt(*in.ExpiresAt)
	}
	key, err := create.Save(ctx)
	if err != nil {
		return AppKeyOut{}, err
	}
	for _, collection := range in.Collections {
		if _, err := tx.AppKeyCollection.Create().
			SetAppKeyID(key.ID).
			SetGroupID(collection.CollectionID).
			SetAccess(appkeycollection.Access(collection.Access)).
			Save(ctx); err != nil {
			return AppKeyOut{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AppKeyOut{}, err
	}

	loaded, err := r.db.AppKey.Query().
		Where(appkey.ID(key.ID)).
		WithCollections().
		Only(ctx)
	if err != nil {
		return AppKeyOut{}, err
	}
	return mapAppKey(loaded), nil
}

func (r *AppKeyRepository) GetByID(ctx context.Context, id uuid.UUID) (AppKeyOut, error) {
	key, err := r.db.AppKey.Query().
		Where(appkey.ID(id)).
		WithCollections().
		Only(ctx)
	if err != nil {
		return AppKeyOut{}, err
	}
	return mapAppKey(key), nil
}

// GetByTokenHash returns the key row matching the keyed hash, including revoked
// and expired rows so the caller can reject them without consulting the
// account status dependency.
func (r *AppKeyRepository) GetByTokenHash(ctx context.Context, hash []byte) (AppKeyOut, error) {
	key, err := r.db.AppKey.Query().
		Where(appkey.Token(hash)).
		WithCollections().
		Only(ctx)
	if err != nil {
		return AppKeyOut{}, err
	}
	return mapAppKey(key), nil
}

// ListByUser returns the non-revoked key metadata for one profile.
func (r *AppKeyRepository) ListByUser(ctx context.Context, userID uuid.UUID) ([]AppKeyOut, error) {
	rows, err := r.db.AppKey.Query().
		Where(appkey.UserID(userID), appkey.RevokedAtIsNil()).
		WithCollections().
		Order(ent.Desc(appkey.FieldCreatedAt), ent.Asc(appkey.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AppKeyOut, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapAppKey(row))
	}
	return out, nil
}

// Revoke permanently ends one key. Repeating the revoke for an owned key is
// safe; another profile's key or an unknown ID is reported as not found.
func (r *AppKeyRepository) Revoke(ctx context.Context, userID, id uuid.UUID, at time.Time, reason string) error {
	n, err := r.db.AppKey.Update().
		Where(appkey.ID(id), appkey.UserID(userID), appkey.RevokedAtIsNil()).
		SetRevokedAt(at).
		SetRevokedReason(reason).
		Save(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	exists, err := r.db.AppKey.Query().
		Where(appkey.ID(id), appkey.UserID(userID)).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return &ent.NotFoundError{}
	}
	return nil
}

func (r *AppKeyRepository) TouchLastUsed(ctx context.Context, id uuid.UUID, at time.Time) error {
	_, err := r.db.AppKey.Update().
		Where(appkey.ID(id), appkey.RevokedAtIsNil()).
		SetLastUsedAt(at).
		Save(ctx)
	return err
}

// DeleteAll removes every App key, for the restore recovery gate. Normal
// self-hosted API keys and browser sessions live in separate tables and are
// handled by their own restore rules.
func (r *AppKeyRepository) DeleteAll(ctx context.Context) (int, error) {
	return r.db.AppKey.Delete().Exec(ctx)
}
