// Package repo provides the data access layer for the application.
package repo

import (
	"context"

	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/search"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// AllRepos is a container for all the repository interfaces
type AllRepos struct {
	Users               *UserRepository
	AuthTokens          *TokenRepository
	PasswordResetTokens *PasswordResetTokenRepository
	APIKeys             *APIKeyRepository
	Groups              *GroupRepository
	Commercial          *CommercialRepository
	Entities            *EntityRepository
	EntityTypes         *EntityTypeRepository
	EntityTemplates     *EntityTemplatesRepository
	Tags                *TagRepository
	Attachments         *AttachmentRepo
	MaintEntry          *MaintenanceEntryRepository
	Notifiers           *NotifierRepository
	Exports             *ExportRepository
	HostedSessions      *HostedSessionRepository
	AppKeys             *AppKeyRepository
	Restore             *RestoreRepository
	Offline             *OfflineStateRepository
}

// New constructs the repository container. searchEngine selects the free-text
// search implementation; nil falls back to the default database engine.
func New(db *ent.Client, bus *eventbus.EventBus, storage config.Storage, pubSubConn string, thumbnail config.Thumbnail, searchEngine search.Engine) *AllRepos {
	installOfflineStateSchema(db)
	if _, err := ensureOfflineWriteState(context.Background(), db); err != nil {
		log.Error().Str("event", oplog.EventServiceLifecycle).
			Str("error_type", oplog.ErrorType(err)).
			Str("code", "offline_write_state").
			Msg("failed to initialize offline write state")
	}
	if searchEngine == nil {
		searchEngine = search.NewDatabaseEngine(db)
	}
	attachments := &AttachmentRepo{
		db:         db,
		storage:    storage,
		pubSubConn: pubSubConn,
		thumbnail:  thumbnail,
	}
	entities := &EntityRepository{db, bus, attachments, searchEngine}
	repos := &AllRepos{
		Users:               &UserRepository{db},
		AuthTokens:          &TokenRepository{db},
		PasswordResetTokens: &PasswordResetTokenRepository{db},
		APIKeys:             NewAPIKeyRepository(db),
		Groups:              NewGroupRepository(db, attachments),
		Commercial:          &CommercialRepository{db: db},
		Entities:            entities,
		EntityTypes:         &EntityTypeRepository{db, bus},
		EntityTemplates:     &EntityTemplatesRepository{db, bus},
		Tags:                &TagRepository{db, bus},
		Attachments:         attachments,
		MaintEntry:          &MaintenanceEntryRepository{db},
		Notifiers:           NewNotifierRepository(db),
		Exports:             &ExportRepository{db},
		HostedSessions:      &HostedSessionRepository{db: db},
		AppKeys:             NewAppKeyRepository(db),
		Restore:             &RestoreRepository{db: db},
		Offline:             NewOfflineStateRepository(db),
	}
	if err := entities.ReconcileOfflineFileTasks(context.Background()); err != nil {
		log.Warn().Str("event", oplog.EventServiceLifecycle).
			Str("error_type", oplog.ErrorType(err)).
			Str("code", "offline_file_tasks").
			Msg("offline file task reconciliation is still pending")
	}
	return repos
}
