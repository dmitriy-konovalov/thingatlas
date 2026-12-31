package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authroles"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var (
	oneWeek = time.Hour * 24 * 7
	// defaultAPIKeyTTL bounds the lifetime of an API key created without an
	// explicit expiry. A password change revokes sessions but deliberately
	// leaves API keys alone (matching how API credentials behave elsewhere),
	// so without a default TTL a leaked key would stay valid for the life of
	// the account. Callers that need a longer-lived key pass ExpiresAt.
	defaultAPIKeyTTL          = time.Hour * 24 * 30
	passwordResetTokenTTL     = time.Hour
	ErrorInvalidLogin         = errors.New("invalid username or password")
	ErrorInvalidToken         = errors.New("invalid token")
	ErrorMailerNotConfigured  = errors.New("password reset by email is unavailable: SMTP is not configured")
	ErrorPasswordResetInvalid = errors.New("password reset link is invalid or has expired")
	ErrorPasswordTooShort     = fmt.Errorf("password must be at least %d characters", PasswordMinLength)
)

// PasswordMinLength is the minimum length enforced server-side for any flow
// that sets a user password (registration, reset, change). Matches the value
// already documented by the password reset handler's OpenAPI spec.
const PasswordMinLength = 6

type UserService struct {
	repos          *repo.AllRepos
	mailer         *mailer.Mailer
	hostedSessions *HostedSessionService
}

type (
	UserRegistration struct {
		GroupToken string `json:"token"`
		Name       string `json:"name"`
		Email      string `json:"email"`
		Password   string `json:"password"`
	}
	UserAuthTokenDetail struct {
		Raw             string    `json:"raw"`
		AttachmentToken string    `json:"attachmentToken"`
		ExpiresAt       time.Time `json:"expiresAt"`
		// UserID and HostedSessionID identify the local profile and bound
		// hosted session for server-side flows that continue after sign-in.
		UserID          uuid.UUID `json:"-"`
		HostedSessionID uuid.UUID `json:"-"`
		// InvitationID is set when the sign-in completed an OIDC transaction
		// that was started for an addressed invitation.
		InvitationID uuid.UUID `json:"-"`
		// InvitationBindingFailed reports that the invitation could not be
		// bound to the new session. The user is signed in, but acceptance must
		// be retried from the original link.
		InvitationBindingFailed bool `json:"-"`
	}
	LoginForm struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
)

// RegisterOption customizes RegisterUser behavior.
type RegisterOption func(*registerOptions)

type registerOptions struct {
	skipPasswordValidation bool
}

// SkipPasswordValidation bypasses the PasswordMinLength floor for this
// registration. Reserved for demo seeding, where the operator-supplied
// HBOX_DEMO_PASSWORD must be accepted as-is regardless of length.
func SkipPasswordValidation() RegisterOption {
	return func(o *registerOptions) { o.skipPasswordValidation = true }
}

// RegisterUser creates a new user and group in the data with the provided data. It also bootstraps the user's group
// with default Tags and Locations.
func (svc *UserService) RegisterUser(ctx context.Context, data UserRegistration, opts ...RegisterOption) (repo.UserOut, error) {
	options := registerOptions{}
	for _, o := range opts {
		o(&options)
	}

	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.RegisterUser",
		trace.WithAttributes(
			attribute.Int("user.name.length", len(data.Name)),
			attribute.Int("user.email.length", len(data.Email)),
			attribute.Int("user.password.length", len(data.Password)),
			attribute.Bool("registration.has_group_token", data.GroupToken != ""),
		))
	defer span.End()

	// Reject too-short (and empty) passwords before any DB work. The reset and
	// change-password flows enforce the same floor; registration was the gap.
	if !options.skipPasswordValidation && len(data.Password) < PasswordMinLength {
		span.SetAttributes(attribute.String("registration.outcome", "password_too_short"))
		return repo.UserOut{}, ErrorPasswordTooShort
	}

	// Don't log the raw invitation token — it's a single-use credential that
	// grants group membership and is replayable from log aggregators until it
	// expires. The boolean is enough for diagnostics.
	log.Debug().Str("event", oplog.EventUserAccount).
		Bool("has_group_token", data.GroupToken != "").
		Msg("Registering new user")

	var (
		err   error
		group repo.Group
		token repo.GroupInvitation

		// creatingGroup is true if the user is creating a new group.
		creatingGroup = false
	)

	switch data.GroupToken {
	case "":
		groupCtx, groupSpan := entityServiceTracer().Start(ctx, "service.UserService.RegisterUser.createGroup")
		log.Debug().Str("event", oplog.EventUserAccount).Msg("creating new group")
		creatingGroup = true
		group, err = svc.repos.Groups.GroupCreate(groupCtx, fmt.Sprintf("%s's Home", data.Name), uuid.Nil)
		if err != nil {
			recordServiceSpanError(groupSpan, err)
			groupSpan.End()
			recordServiceSpanError(span, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to create group")
			return repo.UserOut{}, err
		}
		groupSpan.SetAttributes(attribute.String("group.id", group.ID.String()))
		groupSpan.End()
	default:
		joinCtx, joinSpan := entityServiceTracer().Start(ctx, "service.UserService.RegisterUser.joinGroup")
		log.Debug().Str("event", oplog.EventUserAccount).Msg("joining existing group")
		token, err = svc.repos.Groups.InvitationGet(joinCtx, hasher.HashToken(data.GroupToken))
		if err != nil {
			recordServiceSpanError(joinSpan, err)
			joinSpan.End()
			recordServiceSpanError(span, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to get invitation token")
			return repo.UserOut{}, err
		}

		if token.ExpiresAt.Before(time.Now()) {
			err := errors.New("invitation expired")
			joinSpan.SetAttributes(attribute.String("invitation.error", "expired"))
			recordServiceSpanError(joinSpan, err)
			joinSpan.End()
			recordServiceSpanError(span, err)
			return repo.UserOut{}, err
		}
		if token.Uses <= 0 {
			err := errors.New("invitation used up")
			joinSpan.SetAttributes(attribute.String("invitation.error", "used_up"))
			recordServiceSpanError(joinSpan, err)
			joinSpan.End()
			recordServiceSpanError(span, err)
			return repo.UserOut{}, err
		}

		group = token.Group
		joinSpan.SetAttributes(
			attribute.String("group.id", group.ID.String()),
			attribute.Int("invitation.uses_remaining", token.Uses),
		)
		joinSpan.End()
	}

	span.SetAttributes(
		attribute.String("group.id", group.ID.String()),
		attribute.Bool("registration.creating_group", creatingGroup),
	)

	hashed, err := hasher.HashPasswordCtx(ctx, data.Password)
	if err != nil {
		recordServiceSpanError(span, err)
		log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to hash password")
		return repo.UserOut{}, err
	}
	usrCreate := repo.UserCreate{
		Name:           data.Name,
		Email:          data.Email,
		Password:       &hashed,
		IsSuperuser:    false,
		DefaultGroupID: group.ID,
		IsOwner:        creatingGroup,
	}

	// Claim an invitation use before the user and membership are committed. The
	// guarded decrement is atomic, so concurrent registrations racing on the same
	// token can't all pass the Uses check above and oversubscribe it; losers fail
	// here without creating anything. The use is handed back if creation fails.
	if token.ID != uuid.Nil {
		decCtx, decSpan := entityServiceTracer().Start(ctx, "service.UserService.RegisterUser.decrementInvitation")
		log.Debug().Str("event", oplog.EventUserAccount).Msg("decrementing invitation token")
		err = svc.repos.Groups.InvitationDecrement(decCtx, token.ID)
		if err != nil {
			recordServiceSpanError(decSpan, err)
			decSpan.End()
			recordServiceSpanError(span, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to update invitation token")
			return repo.UserOut{}, err
		}
		decSpan.End()
	}

	usr, err := svc.repos.Users.Create(ctx, usrCreate)
	if err != nil {
		recordServiceSpanError(span, err)
		if token.ID != uuid.Nil {
			if refundErr := svc.repos.Groups.InvitationRefund(context.WithoutCancel(ctx), token.ID); refundErr != nil {
				log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(refundErr)).Msg("Failed to refund invitation token use")
			}
		}
		return repo.UserOut{}, err
	}
	span.SetAttributes()
	log.Debug().Str("event", oplog.EventUserAccount).Msg("user created")

	// Create the default tags and locations for the group.
	if creatingGroup {
		bootstrapCtx, bootstrapSpan := entityServiceTracer().Start(ctx, "service.UserService.RegisterUser.bootstrap")
		log.Debug().Str("event", oplog.EventUserAccount).Msg("creating default tags")
		tagsCreated := 0
		for _, tag := range defaultTags() {
			_, err := svc.repos.Tags.Create(bootstrapCtx, usr.DefaultGroupID, tag)
			if err != nil {
				recordServiceSpanError(bootstrapSpan, err)
				bootstrapSpan.End()
				recordServiceSpanError(span, err)
				return repo.UserOut{}, err
			}
			tagsCreated++
		}

		log.Debug().Str("event", oplog.EventUserAccount).Msg("creating default locations")
		locsCreated := 0
		// Seeded defaults are collection bootstrap data, not a user action, and
		// must not create baseline history for a new collection.
		locationBootstrapCtx := repo.WithEntityHistorySuppressed(bootstrapCtx)
		for _, loc := range defaultLocations() {
			_, err := svc.repos.Entities.CreateContainer(locationBootstrapCtx, usr.DefaultGroupID, loc)
			if err != nil {
				recordServiceSpanError(bootstrapSpan, err)
				bootstrapSpan.End()
				recordServiceSpanError(span, err)
				return repo.UserOut{}, err
			}
			locsCreated++
		}

		// Seeding locations lazily creates the "Location" entity type, but the
		// "Item" type isn't created until the first item — leaving the new group
		// unable to create items via the UI. Ensure both exist up front.
		if err := ensureDefaultEntityTypes(bootstrapCtx, svc.repos, usr.DefaultGroupID); err != nil {
			recordServiceSpanError(bootstrapSpan, err)
			bootstrapSpan.End()
			recordServiceSpanError(span, err)
			return repo.UserOut{}, err
		}

		bootstrapSpan.SetAttributes(
			attribute.Int("tags.created.count", tagsCreated),
			attribute.Int("locations.created.count", locsCreated),
		)
		bootstrapSpan.End()
	}

	return usr, nil
}

// GetSelf returns the user that is currently logged in based of the token provided within
func (svc *UserService) GetSelf(ctx context.Context, requestToken string) (repo.UserOut, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.GetSelf",
		trace.WithAttributes(attribute.Int("token.length", len(requestToken))))
	defer span.End()

	hash := hasher.HashToken(requestToken)
	out, err := svc.repos.AuthTokens.GetUserFromToken(ctx, hash)
	if err != nil {
		span.SetAttributes(attribute.Bool("user.found", false))
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
		}
		return out, err
	}
	span.SetAttributes(
		attribute.Bool("user.found", true),
	)
	return out, nil
}

func (svc *UserService) UpdateSelf(ctx context.Context, id uuid.UUID, data repo.UserUpdate) (repo.UserOut, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.UpdateSelf",
		trace.WithAttributes())
	defer span.End()

	err := svc.repos.Users.Update(ctx, id, data)
	if err != nil {
		recordServiceSpanError(span, err)
		return repo.UserOut{}, err
	}

	out, err := svc.repos.Users.GetOneID(ctx, id)
	if err != nil {
		recordServiceSpanError(span, err)
	}
	return out, err
}

// ============================================================================
// User Authentication

func (svc *UserService) createSessionToken(ctx context.Context, userID uuid.UUID, extendedSession bool) (UserAuthTokenDetail, error) {
	return svc.createSessionTokenWithSession(ctx, userID, extendedSession, uuid.Nil)
}

func (svc *UserService) createSessionTokenWithSession(ctx context.Context, userID uuid.UUID, extendedSession bool, hostedSessionID uuid.UUID) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.createSessionToken",
		trace.WithAttributes(
			attribute.Bool("session.extended", extendedSession),
		))
	defer span.End()

	expiresAt, err := svc.sessionTokenExpiry(ctx, extendedSession, hostedSessionID)
	if err != nil {
		recordServiceSpanError(span, err)
		return UserAuthTokenDetail{}, err
	}

	attachmentToken := hasher.GenerateTokenCtx(ctx)
	span.SetAttributes(attribute.String("session.expires_at", expiresAt.Format(time.RFC3339)))

	var sessionID *uuid.UUID
	if hostedSessionID != uuid.Nil {
		sessionID = &hostedSessionID
	}
	attachmentData := repo.UserAuthTokenCreate{
		UserID:    userID,
		TokenHash: attachmentToken.Hash,
		ExpiresAt: expiresAt,
		SessionID: sessionID,
	}

	attCtx, attSpan := entityServiceTracer().Start(ctx, "service.UserService.createSessionToken.attachmentToken")
	_, err = svc.repos.AuthTokens.CreateToken(attCtx, attachmentData, authroles.RoleAttachments)
	if err != nil {
		recordServiceSpanError(attSpan, err)
		attSpan.End()
		recordServiceSpanError(span, err)
		return UserAuthTokenDetail{}, err
	}
	attSpan.End()

	userToken := hasher.GenerateTokenCtx(ctx)
	data := repo.UserAuthTokenCreate{
		UserID:    userID,
		TokenHash: userToken.Hash,
		ExpiresAt: expiresAt,
		SessionID: sessionID,
	}

	userCtx, userSpan := entityServiceTracer().Start(ctx, "service.UserService.createSessionToken.userToken")
	created, err := svc.repos.AuthTokens.CreateToken(userCtx, data, authroles.RoleUser)
	if err != nil {
		recordServiceSpanError(userSpan, err)
		userSpan.End()
		recordServiceSpanError(span, err)
		return UserAuthTokenDetail{}, err
	}
	userSpan.End()

	return UserAuthTokenDetail{
		Raw:             userToken.Raw,
		ExpiresAt:       created.ExpiresAt,
		AttachmentToken: attachmentToken.Raw,
		UserID:          userID,
		HostedSessionID: hostedSessionID,
	}, nil
}

// sessionTokenExpiry returns the deadline shared by a new user token and its
// attachment token. Only tokens bound to a real hosted session use the
// session's absolute lifetime; local, self-hosted and unbound tokens keep
// their previous one-week or four-week TTLs.
func (svc *UserService) sessionTokenExpiry(ctx context.Context, extendedSession bool, hostedSessionID uuid.UUID) (time.Time, error) {
	if hostedSessionID != uuid.Nil {
		if svc.hostedSessions == nil {
			return time.Time{}, ErrHostedSessionRevoked
		}
		session, err := svc.repos.HostedSessions.Get(ctx, hostedSessionID)
		if err != nil {
			return time.Time{}, err
		}
		if session.RevokedAt != nil || svc.hostedSessions.deadlinePassed(ctx, session, svc.hostedSessions.now()) {
			return time.Time{}, ErrHostedSessionRevoked
		}
		return HostedSessionDeadline(session.CreatedAt), nil
	}

	now := time.Now()
	if extendedSession {
		return now.Add(oneWeek * 4), nil
	}
	return now.Add(oneWeek), nil
}

// Login is the main local-credential login path. The span and its sub-spans capture
// every branch (user-not-found, OIDC-only user, password mismatch, password rehash)
// so an intermittent password rejection trace points directly at the failing step.
func (svc *UserService) Login(ctx context.Context, username, password string, extendedSession bool) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.Login",
		trace.WithAttributes(
			attribute.Int("user.email.length", len(username)),
			attribute.Int("password.length", len(password)),
			attribute.Bool("session.extended", extendedSession),
		))
	defer span.End()

	usr, err := svc.repos.Users.GetOneEmail(ctx, username)
	if err != nil {
		span.SetAttributes(
			attribute.Bool("user.found", false),
			attribute.String("login.outcome", "user_not_found"),
		)
		// Run a real argon2id comparison against a valid dummy hash so response
		// timing matches the "user found" path. Without this the absence of hashing
		// work would reveal that the account does not exist.
		_, dummySpan := entityServiceTracer().Start(ctx, "service.UserService.Login.timingDummy",
			trace.WithAttributes(attribute.String("reason", "user_not_found")))
		hasher.CheckDummyPasswordHashCtx(ctx)
		dummySpan.End()
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}
	span.SetAttributes(
		attribute.Bool("user.found", true),
		attribute.Bool("user.has_password_hash", usr.PasswordHash != ""),
		attribute.Bool("user.has_oidc", usr.OidcIssuer != nil && usr.OidcSubject != nil),
	)

	// SECURITY: Deny login for users with null or empty password (OIDC users)
	if usr.PasswordHash == "" {
		oplog.Warn(ctx, oplog.EventLocalLogin).Str("code", "no_password_hash").
			Msg("Login attempt blocked for user with null password")
		span.SetAttributes(attribute.String("login.outcome", "blocked_no_password_hash"))
		_, dummySpan := entityServiceTracer().Start(ctx, "service.UserService.Login.timingDummy",
			trace.WithAttributes(attribute.String("reason", "no_password_hash")))
		hasher.CheckDummyPasswordHashCtx(ctx)
		dummySpan.End()
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	check, rehash := hasher.CheckPasswordHashCtx(ctx, password, usr.PasswordHash)
	span.SetAttributes(
		attribute.Bool("password.match", check),
		attribute.Bool("password.rehash_needed", rehash),
	)

	if !check {
		span.SetAttributes(attribute.String("login.outcome", "password_mismatch"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	if rehash {
		rehashCtx, rehashSpan := entityServiceTracer().Start(ctx, "service.UserService.Login.rehash",
			trace.WithAttributes())
		hash, err := hasher.HashPasswordCtx(rehashCtx, password)
		if err != nil {
			recordServiceSpanError(rehashSpan, err)
			rehashSpan.End()
			recordServiceSpanError(span, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to hash password")
			return UserAuthTokenDetail{}, err
		}
		err = svc.repos.Users.ChangePassword(rehashCtx, usr.ID, hash)
		if err != nil {
			recordServiceSpanError(rehashSpan, err)
			rehashSpan.End()
			recordServiceSpanError(span, err)
			return UserAuthTokenDetail{}, err
		}
		rehashSpan.End()
	}

	span.SetAttributes(attribute.String("login.outcome", "success"))
	out, err := svc.createSessionToken(ctx, usr.ID, extendedSession)
	if err != nil {
		recordServiceSpanError(span, err)
	}
	return out, err
}

// LoginOIDC creates a session token for a user authenticated via OIDC.
// It now uses issuer + subject for identity association (OIDC spec compliance).
// If the user doesn't exist, it will create one.
func (svc *UserService) LoginOIDC(ctx context.Context, issuer, subject, email, name string) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.LoginOIDC",
		trace.WithAttributes(
			attribute.Int("oidc.subject.length", len(subject)),
			attribute.Int("oidc.email.length", len(email)),
			attribute.Int("oidc.name.length", len(name)),
		))
	defer span.End()

	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)

	if issuer == "" || subject == "" {
		oplog.Warn(ctx, oplog.EventHostedOIDC).Str("code", "missing_issuer_or_subject").
			Msg("OIDC login missing issuer or subject")
		span.SetAttributes(attribute.String("oidc.outcome", "missing_issuer_or_subject"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	// Try to get existing user by OIDC identity
	usr, err := svc.repos.Users.GetOneOIDC(ctx, issuer, subject)
	if err != nil {
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
			oplog.Warn(ctx, oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Str("code", "identity_lookup_failed").
				Msg("failed to look up user by OIDC identity")
			return UserAuthTokenDetail{}, err
		}
		// Not found: attempt migration path by email (legacy) if email provided
		if email != "" {
			migrationCtx, migrationSpan := entityServiceTracer().Start(ctx, "service.UserService.LoginOIDC.legacyEmailMigration")
			legacyUsr, lerr := svc.repos.Users.GetOneEmail(migrationCtx, email)
			if lerr == nil {
				oplog.Info(ctx, oplog.EventHostedOIDC).Str("code", "legacy_email_migration").
					Msg("migrating legacy email-based OIDC user to issuer and subject")
				if uerr := svc.repos.Users.SetOIDCIdentity(migrationCtx, legacyUsr.ID, issuer, subject); uerr == nil {
					usr = legacyUsr
					migrationSpan.SetAttributes(
						attribute.String("oidc.migration.outcome", "migrated"),
					)
				} else {
					migrationSpan.SetAttributes(attribute.String("oidc.migration.outcome", "set_identity_failed"))
					recordServiceSpanError(migrationSpan, uerr)
					oplog.Warn(ctx, oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(uerr)).Str("code", "legacy_email_migration_failed").
						Msg("failed to set OIDC identity on legacy user")
				}
			} else {
				migrationSpan.SetAttributes(attribute.String("oidc.migration.outcome", "no_legacy_user"))
			}
			migrationSpan.End()
		}
	}

	// Create user if still not resolved
	if usr.ID == uuid.Nil {
		oplog.Debug(ctx, oplog.EventHostedOIDC).Str("code", "creating_user").
			Msg("OIDC user not found, creating new user")
		span.SetAttributes(attribute.String("oidc.outcome", "creating_user"))
		usr, err = svc.registerOIDCUser(ctx, issuer, subject, email, name)
		if err != nil {
			if ent.IsConstraintError(err) {
				if usr2, gerr := svc.repos.Users.GetOneOIDC(ctx, issuer, subject); gerr == nil {
					oplog.Info(ctx, oplog.EventHostedOIDC).Str("code", "concurrent_create_resolved").
						Msg("OIDC user created concurrently; proceeding")
					usr = usr2
					span.SetAttributes(attribute.String("oidc.outcome", "concurrent_create_resolved"))
				} else {
					recordServiceSpanError(span, gerr)
					oplog.Warn(ctx, oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(gerr)).Str("code", "constraint_lookup_failed").
						Msg("failed to fetch user after constraint error")
					return UserAuthTokenDetail{}, gerr
				}
			} else {
				recordServiceSpanError(span, err)
				oplog.Warn(ctx, oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Str("code", "create_user_failed").
					Msg("failed to create OIDC user")
				return UserAuthTokenDetail{}, err
			}
		}
	} else {
		span.SetAttributes(attribute.String("oidc.outcome", "existing_user"))
	}

	span.SetAttributes()
	out, err := svc.createSessionToken(ctx, usr.ID, true)
	if err != nil {
		recordServiceSpanError(span, err)
	}
	return out, err
}

// LoginHostedIdentity resolves a validated hosted identity to its local
// profile and starts a session. The (issuer, subject) pair is the only lookup
// key: a matching email must never select or claim another profile. A first
// sign-in creates one profile without a collection, and later sign-ins keep the
// same local UUID even after the verified email changes.
func (svc *UserService) LoginHostedIdentity(ctx context.Context, issuer, subject, email, name string) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.LoginHostedIdentity",
		trace.WithAttributes(
			attribute.Int("oidc.subject.length", len(subject)),
			attribute.Int("oidc.email.length", len(email)),
		))
	defer span.End()

	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if issuer == "" || subject == "" || email == "" {
		span.SetAttributes(attribute.String("hosted.outcome", "missing_identity_claim"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	usr, err := svc.repos.Users.GetOneOIDC(ctx, issuer, subject)
	if err != nil {
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
			return UserAuthTokenDetail{}, err
		}

		if name == "" {
			name = email
		}
		span.SetAttributes(attribute.String("hosted.outcome", "creating_profile"))
		usr, err = svc.repos.Users.CreateHostedProfile(ctx, name, email, issuer, subject)
		if err != nil {
			// The unique (issuer, subject) index makes concurrent first
			// sign-ins converge on the profile the winner created. A unique
			// email conflict with an unrelated profile is not recoverable:
			// it must deny this sign-in rather than link the two identities.
			if ent.IsConstraintError(err) {
				if existing, getErr := svc.repos.Users.GetOneOIDC(ctx, issuer, subject); getErr == nil {
					usr = existing
					span.SetAttributes(attribute.String("hosted.outcome", "concurrent_profile_resolved"))
				} else {
					recordServiceSpanError(span, getErr)
					span.SetAttributes(attribute.String("hosted.outcome", "email_conflict"))
					return UserAuthTokenDetail{}, ErrorInvalidLogin
				}
			} else {
				recordServiceSpanError(span, err)
				return UserAuthTokenDetail{}, err
			}
		}
	} else {
		span.SetAttributes(attribute.String("hosted.outcome", "existing_profile"))
	}

	// The verified email is an attribute, not the identity key. Refresh it for
	// the same profile when the provider reports a new address, but never
	// reassign a profile that another local email already belongs to.
	if name == "" {
		name = usr.Name
	}
	if !strings.EqualFold(usr.Email, email) || name != usr.Name {
		updateErr := svc.repos.Users.Update(ctx, usr.ID, repo.UserUpdate{Name: name, Email: email})
		if updateErr != nil {
			if ent.IsConstraintError(updateErr) {
				// Another profile already owns the newly verified address.
				// Do not sign in with an address the local profile cannot
				// represent, and never move either profile's email.
				span.SetAttributes(attribute.String("hosted.email_update", "conflict"))
				return UserAuthTokenDetail{}, ErrorInvalidLogin
			}
			recordServiceSpanError(span, updateErr)
			span.SetAttributes(attribute.String("hosted.email_update", "failed"))
			return UserAuthTokenDetail{}, updateErr
		}
		span.SetAttributes(attribute.String("hosted.email_update", "updated"))
	}

	span.SetAttributes()
	out, err := svc.createSessionToken(ctx, usr.ID, true)
	if err != nil {
		recordServiceSpanError(span, err)
	}
	return out, err
}

// LoginHostedIdentityWithSession resolves the hosted profile and binds the new
// application session to the provider browser session. The provider access,
// refresh and ID tokens stay server-side for bounded introspection and
// RP-initiated logout.
func (svc *UserService) LoginHostedIdentityWithSession(
	ctx context.Context,
	issuer, subject, email, name, sid, accessToken, refreshToken, idToken string,
	accessExpiresAt time.Time,
) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.LoginHostedIdentityWithSession",
		trace.WithAttributes(
			attribute.Int("oidc.subject.length", len(subject)),
			attribute.Bool("oidc.has_sid", sid != ""),
		))
	defer span.End()

	if strings.TrimSpace(sid) == "" {
		span.SetAttributes(attribute.String("hosted.outcome", "missing_sid"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}
	if accessToken == "" {
		span.SetAttributes(attribute.String("hosted.outcome", "missing_access_token"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}
	if svc.hostedSessions == nil {
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	// Resolve or create the local profile with the same rules as the plain
	// hosted login. The identity key, never the email, selects the profile.
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if issuer == "" || subject == "" || email == "" {
		span.SetAttributes(attribute.String("hosted.outcome", "missing_identity_claim"))
		return UserAuthTokenDetail{}, ErrorInvalidLogin
	}

	usr, err := svc.repos.Users.GetOneOIDC(ctx, issuer, subject)
	if err != nil {
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
			return UserAuthTokenDetail{}, err
		}
		if name == "" {
			name = email
		}
		usr, err = svc.repos.Users.CreateHostedProfile(ctx, name, email, issuer, subject)
		if err != nil {
			if ent.IsConstraintError(err) {
				if existing, getErr := svc.repos.Users.GetOneOIDC(ctx, issuer, subject); getErr == nil {
					usr = existing
				} else {
					recordServiceSpanError(span, getErr)
					span.SetAttributes(attribute.String("hosted.outcome", "email_conflict"))
					return UserAuthTokenDetail{}, ErrorInvalidLogin
				}
			} else {
				recordServiceSpanError(span, err)
				return UserAuthTokenDetail{}, err
			}
		}
	}
	if name == "" {
		name = usr.Name
	}
	if !strings.EqualFold(usr.Email, email) || name != usr.Name {
		updateErr := svc.repos.Users.Update(ctx, usr.ID, repo.UserUpdate{Name: name, Email: email})
		if updateErr != nil {
			if ent.IsConstraintError(updateErr) {
				span.SetAttributes(attribute.String("hosted.email_update", "conflict"))
				return UserAuthTokenDetail{}, ErrorInvalidLogin
			}
			recordServiceSpanError(span, updateErr)
			return UserAuthTokenDetail{}, updateErr
		}
	}

	if accessExpiresAt.IsZero() {
		accessExpiresAt = time.Now().Add(5 * time.Minute)
	}
	sessionID, err := svc.hostedSessions.Start(ctx, repo.HostedSessionCreate{
		UserID:          usr.ID,
		Issuer:          issuer,
		Subject:         subject,
		SID:             sid,
		AccessToken:     accessToken,
		IDToken:         idToken,
		RefreshToken:    refreshToken,
		AccessExpiresAt: accessExpiresAt,
	})
	if err != nil {
		recordServiceSpanError(span, err)
		return UserAuthTokenDetail{}, err
	}
	span.SetAttributes()

	out, err := svc.createSessionTokenWithSession(ctx, usr.ID, true, sessionID)
	if err != nil {
		// A token-issuance failure must not leave a live session behind.
		if revokeErr := svc.hostedSessions.Revoke(context.WithoutCancel(ctx), sessionID, "token_issue_failed"); revokeErr != nil {
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(revokeErr)).Msg("failed to revoke hosted session after token issuance failure")
		}
		recordServiceSpanError(span, err)
		return UserAuthTokenDetail{}, err
	}
	return out, nil
}

// registerOIDCUser creates a new user for OIDC authentication with issuer+subject identity.
func (svc *UserService) registerOIDCUser(ctx context.Context, issuer, subject, email, name string) (repo.UserOut, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.registerOIDCUser",
		trace.WithAttributes(
			attribute.Int("oidc.subject.length", len(subject)),
		))
	defer span.End()

	group, err := svc.repos.Groups.GroupCreate(ctx, "Home", uuid.Nil)
	if err != nil {
		recordServiceSpanError(span, err)
		log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to create group for OIDC user")
		return repo.UserOut{}, err
	}
	span.SetAttributes(attribute.String("group.id", group.ID.String()))

	usrCreate := repo.UserCreate{
		Name:           name,
		Email:          email,
		Password:       nil,
		IsSuperuser:    false,
		DefaultGroupID: group.ID,
		IsOwner:        true,
	}

	entUser, err := svc.repos.Users.CreateWithOIDC(ctx, usrCreate, issuer, subject)
	if err != nil {
		recordServiceSpanError(span, err)
		return repo.UserOut{}, err
	}
	span.SetAttributes()

	bootstrapCtx, bootstrapSpan := entityServiceTracer().Start(ctx, "service.UserService.registerOIDCUser.bootstrap")
	oplog.Debug(ctx, oplog.EventHostedOIDC).Str("code", "creating_default_tags").
		Msg("creating default tags for OIDC user")
	tagsCreated := 0
	for _, tag := range defaultTags() {
		_, err := svc.repos.Tags.Create(bootstrapCtx, group.ID, tag)
		if err != nil {
			recordServiceSpanError(bootstrapSpan, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to create default tag")
			continue
		}
		tagsCreated++
	}

	oplog.Debug(ctx, oplog.EventHostedOIDC).Str("code", "creating_default_locations").
		Msg("creating default locations for OIDC user")
	locsCreated := 0
	// Seeded defaults are collection bootstrap data, not a user action, and
	// must not create baseline history for a new collection.
	locationBootstrapCtx := repo.WithEntityHistorySuppressed(bootstrapCtx)
	for _, loc := range defaultLocations() {
		_, err := svc.repos.Entities.CreateContainer(locationBootstrapCtx, group.ID, loc)
		if err != nil {
			recordServiceSpanError(bootstrapSpan, err)
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to create default location")
			continue
		}
		locsCreated++
	}

	// Ensure both default entity types exist (see RegisterUser): seeding
	// locations only creates the "Location" type, not "Item".
	if err := ensureDefaultEntityTypes(bootstrapCtx, svc.repos, group.ID); err != nil {
		recordServiceSpanError(bootstrapSpan, err)
		bootstrapSpan.End()
		recordServiceSpanError(span, err)
		log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to ensure default entity types")
		return repo.UserOut{}, err
	}

	bootstrapSpan.SetAttributes(
		attribute.Int("tags.created.count", tagsCreated),
		attribute.Int("locations.created.count", locsCreated),
	)
	bootstrapSpan.End()

	return entUser, nil
}

func (svc *UserService) Logout(ctx context.Context, token string) error {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.Logout",
		trace.WithAttributes(attribute.Int("token.length", len(token))))
	defer span.End()

	hash := hasher.HashToken(token)
	err := svc.repos.AuthTokens.DeleteToken(ctx, hash)
	recordServiceSpanError(span, err)
	return err
}

// LogoutAll revokes every session token for the user, signing them out on all
// devices including the one making the request. It gives a user a way to
// unilaterally invalidate sessions they no longer trust — e.g. after a token is
// leaked or a device is lost — without waiting for the token TTL to elapse.
//
// API keys are deliberate long-lived credentials stored in a separate table and
// are intentionally left untouched; they are managed from the API keys page.
// Returns the number of session tokens revoked.
func (svc *UserService) LogoutAll(ctx context.Context, userID uuid.UUID) (int, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.LogoutAll",
		trace.WithAttributes())
	defer span.End()

	revoked, err := svc.repos.AuthTokens.DeleteAllByUser(ctx, userID)
	if err != nil {
		recordServiceSpanError(span, err)
		return 0, err
	}
	span.SetAttributes(attribute.Int("logout_all.sessions_revoked", revoked))
	return revoked, nil
}

func (svc *UserService) RenewToken(ctx context.Context, token string) (UserAuthTokenDetail, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.RenewToken",
		trace.WithAttributes(attribute.Int("token.length", len(token))))
	defer span.End()

	hash := hasher.HashToken(token)

	dbToken, hostedSessionID, err := svc.repos.AuthTokens.GetUserFromTokenWithSession(ctx, hash)
	if err != nil {
		span.SetAttributes(
			attribute.Bool("user.found", false),
			attribute.String("renew.outcome", "invalid_token"),
		)
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
		}
		return UserAuthTokenDetail{}, ErrorInvalidToken
	}
	span.SetAttributes(
		attribute.Bool("user.found", true),
	)

	// A hosted refresh must recheck the lease on this path as well: the
	// middleware check can be bypassed by a direct service call, and the new
	// token pair must stay inside the same session. The local absolute
	// deadline is enforced before the provider check and does not depend on
	// its success.
	if hostedSessionID != uuid.Nil {
		if svc.hostedSessions == nil {
			return UserAuthTokenDetail{}, ErrorInvalidToken
		}
		session, getErr := svc.repos.HostedSessions.Get(ctx, hostedSessionID)
		if getErr != nil {
			if !ent.IsNotFound(getErr) {
				recordServiceSpanError(span, getErr)
			}
			span.SetAttributes(attribute.String("renew.outcome", "hosted_session_missing"))
			return UserAuthTokenDetail{}, ErrorInvalidToken
		}
		if svc.hostedSessions.deadlinePassed(ctx, session, svc.hostedSessions.now()) {
			span.SetAttributes(attribute.String("renew.outcome", "hosted_session_expired"))
			return UserAuthTokenDetail{}, ErrorInvalidToken
		}
		if err := svc.hostedSessions.Authorize(ctx, hostedSessionID); err != nil {
			span.SetAttributes(attribute.String("renew.outcome", "hosted_session_denied"))
			return UserAuthTokenDetail{}, ErrorInvalidToken
		}
	}

	out, err := svc.createSessionTokenWithSession(ctx, dbToken.ID, false, hostedSessionID)
	if err != nil {
		recordServiceSpanError(span, err)
		if hostedSessionID != uuid.Nil && errors.Is(err, ErrHostedSessionRevoked) {
			span.SetAttributes(attribute.String("renew.outcome", "hosted_session_expired"))
			return UserAuthTokenDetail{}, ErrorInvalidToken
		}
		return out, err
	}

	// Invalidate the just-rotated token so a leaked refresh request can't
	// continue to authenticate alongside the freshly issued one. Done after
	// createSessionToken succeeds — order matters: if the delete ran first and
	// the new-token issuance failed, the caller would be logged out instead of
	// just missing a refresh. Delete failures are non-fatal: the new token is
	// already valid, and the old hash will expire on its own.
	if delErr := svc.repos.AuthTokens.DeleteToken(ctx, hash); delErr != nil {
		recordServiceSpanError(span, delErr)
		log.Warn().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(delErr)).Msg("RenewToken: failed to delete prior session token")
	}
	return out, nil
}

// DeleteSelf deletes the user that is currently logged based of the provided UUID
// There is _NO_ protection against deleting the wrong user, as such this should only
// be used when the identify of the user has been confirmed.
func (svc *UserService) DeleteSelf(ctx context.Context, id uuid.UUID) error {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.DeleteSelf",
		trace.WithAttributes())
	defer span.End()

	err := svc.repos.Users.Delete(ctx, id)
	recordServiceSpanError(span, err)
	return err
}

func (svc *UserService) ChangePassword(ctx Context, current string, new string) (ok bool) {
	spanCtx, span := entityServiceTracer().Start(ctx.Context, "service.UserService.ChangePassword",
		trace.WithAttributes(
			attribute.Int("password.current.length", len(current)),
			attribute.Int("password.new.length", len(new)),
		))
	defer span.End()
	ctx.Context = spanCtx

	usr, err := svc.repos.Users.GetOneID(ctx, ctx.UID)
	if err != nil {
		recordServiceSpanError(span, err)
		span.SetAttributes(attribute.String("change_password.outcome", "user_not_found"))
		return false
	}

	match, _ := hasher.CheckPasswordHashCtx(spanCtx, current, usr.PasswordHash)
	span.SetAttributes(attribute.Bool("password.current.match", match))
	if !match {
		span.SetAttributes(attribute.String("change_password.outcome", "current_password_incorrect"))
		log.Error().Str("event", oplog.EventUserAccount).Str("code", "current_password_incorrect").Msg("failed to change password")
		return false
	}

	hashed, err := hasher.HashPasswordCtx(spanCtx, new)
	if err != nil {
		recordServiceSpanError(span, err)
		span.SetAttributes(attribute.String("change_password.outcome", "hash_failed"))
		log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to hash password")
		return false
	}

	err = svc.repos.Users.ChangePassword(ctx.Context, ctx.UID, hashed)
	if err != nil {
		recordServiceSpanError(span, err)
		span.SetAttributes(attribute.String("change_password.outcome", "persist_failed"))
		log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("Failed to change password")
		return false
	}

	// Revoke every other session for this user. The current request's token
	// is preserved so the caller stays logged in; every other device, browser,
	// or stolen cookie is invalidated atomically with the password change.
	// If the request was authed via API key (no session token in context),
	// fall back to a full revoke — there's nothing to preserve.
	currentRaw := UseTokenCtx(ctx.Context)
	var revokeErr error
	var revoked int
	if currentRaw != "" {
		revoked, revokeErr = svc.repos.AuthTokens.DeleteAllByUserExceptToken(ctx.Context, ctx.UID, hasher.HashToken(currentRaw))
	} else {
		revoked, revokeErr = svc.repos.AuthTokens.DeleteAllByUser(ctx.Context, ctx.UID)
	}
	if revokeErr != nil {
		// The password is already changed — surface the partial-success state
		// in telemetry but still return success to the caller. The caller's
		// password is updated; other sessions will expire on their own.
		recordServiceSpanError(span, revokeErr)
		span.SetAttributes(attribute.String("change_password.outcome", "revoke_failed"))
		log.Warn().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(revokeErr)).Msg("password changed but failed to revoke other sessions")
	}
	span.SetAttributes(attribute.Int("change_password.sessions_revoked", revoked))

	span.SetAttributes(attribute.String("change_password.outcome", "success"))
	return true
}

func (svc *UserService) GetSettings(ctx context.Context, uid uuid.UUID) (map[string]interface{}, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.GetSettings",
		trace.WithAttributes())
	defer span.End()

	out, err := svc.repos.Users.GetSettings(ctx, uid)
	if err != nil {
		recordServiceSpanError(span, err)
		return out, err
	}
	span.SetAttributes(attribute.Int("settings.keys.count", len(out)))
	return out, nil
}

func (svc *UserService) SetSettings(ctx context.Context, uid uuid.UUID, settings map[string]interface{}) error {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.SetSettings",
		trace.WithAttributes(
			attribute.Int("settings.keys.count", len(settings)),
		))
	defer span.End()

	err := svc.repos.Users.SetSettings(ctx, uid, settings)
	recordServiceSpanError(span, err)
	return err
}

// EnsureUserPassword ensures that the user with the given email has the specified password. If the password does not match, it updates the user's password to the new value.
// WARNING: This method bypasses normal checks, it should only be used for demos and/or superuser level administrative processes.
func (svc *UserService) EnsureUserPassword(ctx context.Context, email, password string) error {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.EnsureUserPassword",
		trace.WithAttributes(
			attribute.Int("user.email.length", len(email)),
			attribute.Int("password.length", len(password)),
		))
	defer span.End()

	usr, err := svc.repos.Users.GetOneEmailNoEdges(ctx, email)
	if err != nil {
		if !ent.IsNotFound(err) {
			recordServiceSpanError(span, err)
		}
		span.SetAttributes(attribute.String("ensure.outcome", "user_not_found"))
		return err
	}
	span.SetAttributes()

	match := false
	if usr.PasswordHash != "" {
		match, _ = hasher.CheckPasswordHashCtx(ctx, password, usr.PasswordHash)
	}
	span.SetAttributes(attribute.Bool("password.match", match))
	if !match {
		hash, herr := hasher.HashPasswordCtx(ctx, password)
		if herr != nil {
			recordServiceSpanError(span, herr)
			span.SetAttributes(attribute.String("ensure.outcome", "hash_failed"))
			return herr
		}
		if cerr := svc.repos.Users.ChangePassword(ctx, usr.ID, hash); cerr != nil {
			recordServiceSpanError(span, cerr)
			span.SetAttributes(attribute.String("ensure.outcome", "persist_failed"))
			return cerr
		}
		span.SetAttributes(attribute.String("ensure.outcome", "rehashed"))
		return nil
	}
	span.SetAttributes(attribute.String("ensure.outcome", "noop_match"))
	return nil
}

// ============================================================================
// User API Keys

// CreateAPIKey generates a new static API key for the user. The raw token is
// returned exactly once and must be displayed to the user immediately — only
// the hash is persisted.
func (svc *UserService) CreateAPIKey(ctx context.Context, userID uuid.UUID, in repo.APIKeyCreate) (repo.APIKeyCreatedOut, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.CreateAPIKey",
		trace.WithAttributes(
			attribute.Int("api_key.name.length", len(in.Name)),
			attribute.Bool("api_key.has_expiration", in.ExpiresAt != nil),
		))
	defer span.End()

	expiresAt := in.ExpiresAt
	if expiresAt == nil {
		defaulted := time.Now().Add(defaultAPIKeyTTL)
		expiresAt = &defaulted
	}
	span.SetAttributes(
		attribute.Bool("api_key.expiration.defaulted", in.ExpiresAt == nil),
		attribute.String("api_key.expires_at", expiresAt.Format(time.RFC3339)),
	)

	token := hasher.GenerateAPIKeyCtx(ctx)
	out, err := svc.repos.APIKeys.Create(ctx, userID, in.Name, token.Hash, expiresAt)
	if err != nil {
		recordServiceSpanError(span, err)
		return repo.APIKeyCreatedOut{}, err
	}

	span.SetAttributes(attribute.String("api_key.id", out.ID.String()))
	return repo.APIKeyCreatedOut{
		APIKeyOut: out,
		Token:     token.Raw,
	}, nil
}

func (svc *UserService) ListAPIKeys(ctx context.Context, userID uuid.UUID) ([]repo.APIKeyOut, error) {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.ListAPIKeys",
		trace.WithAttributes())
	defer span.End()

	out, err := svc.repos.APIKeys.GetByUser(ctx, userID)
	if err != nil {
		recordServiceSpanError(span, err)
		return nil, err
	}
	span.SetAttributes(attribute.Int("api_keys.count", len(out)))
	return out, nil
}

func (svc *UserService) DeleteAPIKey(ctx context.Context, userID, id uuid.UUID) error {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.DeleteAPIKey",
		trace.WithAttributes(
			attribute.String("api_key.id", id.String()),
		))
	defer span.End()

	err := svc.repos.APIKeys.Delete(ctx, userID, id)
	if err != nil && !ent.IsNotFound(err) {
		recordServiceSpanError(span, err)
	}
	return err
}

// ExistsByEmail returns true if a user with the given email exists.
func (svc *UserService) ExistsByEmail(ctx context.Context, email string) bool {
	ctx, span := entityServiceTracer().Start(ctx, "service.UserService.ExistsByEmail",
		trace.WithAttributes(attribute.Int("user.email.length", len(email))))
	defer span.End()

	_, err := svc.repos.Users.GetOneEmailNoEdges(ctx, email)
	exists := err == nil
	span.SetAttributes(attribute.Bool("user.exists", exists))
	return exists
}
