package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/graceful"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/utils"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
	"gocloud.dev/pubsub"
)

type recurringRunner interface {
	AddFunc(name string, fn func(ctx context.Context) error)
	AddPlugin(p ...graceful.Plugin)
}

//nolint:gocyclo // flat registry of independently optional tasks; branches are not nested logic
func registerRecurringTasks(app *app, cfg *config.Config, runner recurringRunner) {
	runner.AddFunc("eventbus", app.bus.Run)

	runner.AddFunc("seed_database", func(ctx context.Context) error {
		if cfg.Demo {
			log.Info().Str("event", oplog.EventBackground).Msg("Running in demo mode, creating demo data")
			err := app.SetupDemo()
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to setup demo data")
				return fmt.Errorf("failed to setup demo data: %w", err)
			}
		}
		return nil
	})

	runner.AddPlugin(NewTask("purge-tokens", 24*time.Hour, func(ctx context.Context) {
		_, err := app.repos.AuthTokens.PurgeExpiredTokens(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to purge expired tokens")
		}
	}))

	runner.AddPlugin(NewTask("purge-password-reset-tokens", 24*time.Hour, func(ctx context.Context) {
		_, err := app.repos.PasswordResetTokens.PurgeExpired(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to purge expired password reset tokens")
		}
	}))

	runner.AddPlugin(NewTask("purge-invitations", 24*time.Hour, func(ctx context.Context) {
		_, err := app.repos.Groups.InvitationPurge(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to purge expired invitations")
		}
	}))

	runner.AddPlugin(NewTask("purge-stale-exports", 24*time.Hour, func(ctx context.Context) {
		purgeStaleExports(ctx, app)
	}))

	// A durable final ban can be followed by a failed cleanup. Retry every
	// pending collection deletion well inside the 24-hour cleanup deadline.
	if cfg.Cloud.Enabled {
		runner.AddPlugin(NewTask("purge-deleted-collections", time.Hour, func(ctx context.Context) {
			if err := app.services.Group.RunCollectionDeletionSweep(ctx); err != nil {
				log.Warn().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("collection deletion cleanup is still pending")
			}
		}))

		// Hosted morning maintenance summaries check current settings, owner
		// access, journal state and the restore gate on every attempt. The
		// service itself only starts sending from 08:00 deployment time and
		// retries only confirmed pre-acceptance temporary failures.
		runner.AddPlugin(NewTask("hosted-maintenance-reminders", time.Minute, func(ctx context.Context) {
			app.services.MaintenanceReminders.RunMaintenanceReminders(ctx)
		}))
	}

	// Cloud mode forbids third-party user notifications, so the delivery task
	// is not registered at all.
	if !cfg.Cloud.Enabled {
		runner.AddPlugin(NewTask("send-notifications", time.Hour, func(ctx context.Context) {
			now := time.Now()
			if now.Hour() == 8 {
				log.Debug().Str("event", oplog.EventBackgroundNotifier).Str("code", "send_started").Msg("running notifier delivery")
				err := app.services.BackgroundService.SendNotifiersToday(context.Background())
				if err != nil {
					log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to send notifiers")
				}
			}
		}))
	}

	// Exports are claimed from the database so queued work survives a restart;
	// pubsub remains in-memory even in the hosted pilot.
	runner.AddFunc("collection-export-worker", func(ctx context.Context) error {
		return app.services.Exports.RunWorker(ctx)
	})

	// Hosted mode opens collection import with collection-role checks enforced
	// by the HTTP handler and the import worker; self-hosted mode keeps the
	// same consumer. Queued imports are only applied when their origin still
	// has current authorization.
	runner.AddFunc("collection-import-subscription", func(ctx context.Context) error {
		return runJobSubscription(ctx, cfg, "collection_import", func(ctx context.Context, msg *pubsub.Message) {
			gid, err := uuid.Parse(msg.Metadata["group_id"])
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Str("code", "invalid_group_id").Msg("import job: bad group_id")
				return
			}
			userID, err := uuid.Parse(msg.Metadata["user_id"])
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Str("code", "invalid_user_id").Msg("import job: bad user_id")
				return
			}
			importID, err := uuid.Parse(msg.Metadata["import_id"])
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Str("code", "invalid_import_id").Msg("import job: bad import_id")
				return
			}
			app.services.Exports.RunImport(ctx, gid, userID, importID)
		})
	})

	if cfg.Thumbnail.Enabled {
		runner.AddFunc("create-thumbnails-subscription", func(ctx context.Context) error {
			pubsubString, err := utils.GenerateSubPubConn(cfg.Database.PubSubConnString, "thumbnails")
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate pubsub connection string")
				return err
			}
			topic, err := pubsub.OpenTopic(ctx, pubsubString)
			if err != nil {
				return err
			}
			defer func(topic *pubsub.Topic, ctx context.Context) {
				err := topic.Shutdown(ctx)
				if err != nil {
					log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("fail to shutdown pubsub topic")
				}
			}(topic, ctx)

			subscription, err := pubsub.OpenSubscription(ctx, pubsubString)
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to open pubsub topic")
				return err
			}
			defer func(topic *pubsub.Subscription, ctx context.Context) {
				err := topic.Shutdown(ctx)
				if err != nil {
					log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("fail to shutdown pubsub topic")
				}
			}(subscription, ctx)

			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					msg, err := subscription.Receive(ctx)
					log.Debug().Str("event", oplog.EventBackground).Msg("received thumbnail generation request from pubsub topic")
					if err != nil {
						log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to receive message from pubsub topic")
						continue
					}
					if msg == nil {
						log.Warn().Str("event", oplog.EventBackground).Msg("received nil message from pubsub topic")
						continue
					}
					if !app.services.Restore.WritesOpen() {
						// A restore keeps derived-file work paused until the
						// shared reconciliation; the message is from the lost
						// working copy and must not produce a result.
						msg.Ack()
						log.Warn().Str("event", oplog.EventBackground).Msg("thumbnail generation is paused until the instance restore is reconciled")
						continue
					}
					handleThumbnailMessage(ctx, msg.Metadata, msg.Ack, app.repos.Attachments.CreateThumbnail)
				}
			}
		})
	}

	if cfg.Options.GithubReleaseCheck {
		runner.AddPlugin(NewTask("get-latest-github-release", time.Hour, func(ctx context.Context) {
			log.Debug().Str("event", oplog.EventBackground).Msg("running get latest github release")
			err := app.services.BackgroundService.GetLatestGithubRelease(context.Background())
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to get latest github release")
			}
		}))
	}

	if cfg.Debug.Enabled {
		registerDebugServer(app, cfg, runner)
	}
}

// thumbnailCreator creates the thumbnail for an attachment in a collection.
type thumbnailCreator func(ctx context.Context, groupID, attachmentID uuid.UUID) error

// handleThumbnailMessage processes one thumbnail generation request. The
// message is acknowledged exactly once, whatever the outcome: malformed
// metadata is skipped and a failed CreateThumbnail is only logged, so neither
// can cause the message to be redelivered forever. Only well-formed metadata
// reaches createThumbnail.
func handleThumbnailMessage(ctx context.Context, metadata map[string]string, ack func(), createThumbnail thumbnailCreator) {
	defer ack()

	groupID, err := uuid.Parse(metadata["group_id"])
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Str("code", "invalid_group_id").Msg("thumbnail job: skipping message with invalid group_id")
		return
	}

	attachmentID, err := uuid.Parse(metadata["attachment_id"])
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Str("code", "invalid_attachment_id").Msg("thumbnail job: skipping message with invalid attachment_id")
		return
	}

	if err := createThumbnail(ctx, groupID, attachmentID); err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to create thumbnail")
	}
}

// registerDebugServer starts the pprof/expvar server on loopback.
func registerDebugServer(app *app, cfg *config.Config, runner recurringRunner) {
	runner.AddFunc("debug", func(ctx context.Context) error {
		// Bind to loopback only. pprof/expvar are unauthenticated and would
		// otherwise expose heap snapshots, goroutine dumps, and runtime
		// variables to anyone who can reach Web.Host (typically 0.0.0.0 in
		// a container). Operators who need remote access should tunnel via
		// SSH, e.g. `ssh -L 4000:127.0.0.1:4000 host`.
		addr := fmt.Sprintf("127.0.0.1:%s", cfg.Debug.Port)
		debugserver := http.Server{
			Addr:         addr,
			Handler:      app.debugRouter(),
			ReadTimeout:  cfg.Web.ReadTimeout,
			WriteTimeout: cfg.Web.WriteTimeout,
			IdleTimeout:  cfg.Web.IdleTimeout,
			ErrorLog:     serverErrorLogger(),
		}

		go func() {
			<-ctx.Done()
			_ = debugserver.Shutdown(context.Background())
		}()

		log.Info().Str("event", oplog.EventBackground).Str("code", "debug_server_started").Msg("debug server started")
		return debugserver.ListenAndServe()
	})
	// Print the configuration to the console
	cfg.Print()
}

// runJobSubscription opens a pubsub topic+subscription pair for the given
// topic name and runs handler for each received message. Mirrors the
// thumbnail subscriber's lifecycle: shut down topic and subscription when
// ctx ends; ack every message regardless of handler outcome (no redelivery).
func runJobSubscription(ctx context.Context, cfg *config.Config, topicName string, handler func(context.Context, *pubsub.Message)) error {
	conn, err := utils.GenerateSubPubConn(cfg.Database.PubSubConnString, topicName)
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate pubsub connection string")
		return err
	}
	topic, err := pubsub.OpenTopic(ctx, conn)
	if err != nil {
		return err
	}
	defer func() {
		if err := topic.Shutdown(ctx); err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to shutdown pubsub topic")
		}
	}()

	sub, err := pubsub.OpenSubscription(ctx, conn)
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to open pubsub subscription")
		return err
	}
	defer func() {
		if err := sub.Shutdown(ctx); err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to shutdown pubsub subscription")
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			msg, err := sub.Receive(ctx)
			if err != nil {
				log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to receive message from pubsub topic")
				continue
			}
			if msg == nil {
				continue
			}
			handler(ctx, msg)
			msg.Ack()
		}
	}
}

// purgeStaleExports drops export rows and their blob artifacts older than a
// week — long enough for users to re-download a backup, short enough to not
// pile up. The blob is deleted before the row because the row holds the only
// ArtifactPath pointer; dropping the row first would orphan the blob if the
// bucket is unavailable. Failed rows stay so the next sweep retries.
func purgeStaleExports(ctx context.Context, app *app) {
	cutoff := time.Now().Add(-services.CollectionExportRetention)
	candidates, err := app.repos.Exports.ListOlderThan(ctx, cutoff)
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("failed to list stale exports")
		return
	}
	if len(candidates) == 0 {
		return
	}
	bucket, err := blob.OpenBucket(ctx, app.repos.Attachments.GetConnString())
	if err != nil {
		log.Error().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).Msg("export cleanup: failed to open bucket; deferring purge to next sweep")
		return
	}
	defer func() { _ = bucket.Close() }()
	purged := 0
	for _, e := range candidates {
		if e.ArtifactPath != "" {
			err := bucket.Delete(ctx, app.repos.Attachments.GetFullPath(e.ArtifactPath))
			if err != nil && gcerrors.Code(err) != gcerrors.NotFound {
				log.Warn().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).
					Str("export_id", e.ID.String()).
					Msg("export cleanup: blob delete failed; leaving row for next sweep")
				continue
			}
		}
		if _, err := app.repos.Exports.Delete(ctx, e.GroupID, e.ID); err != nil {
			log.Warn().Str("event", oplog.EventBackground).Str("error_type", oplog.ErrorType(err)).
				Str("export_id", e.ID.String()).
				Msg("export cleanup: row delete failed; leaving for next sweep")
			continue
		}
		purged++
	}
	log.Info().Str("event", oplog.EventBackground).
		Int("purged", purged).
		Int("candidates", len(candidates)).
		Msg("purged stale collection exports")
}
