// Package services provides the core business logic for the application.
package services

import (
	"time"

	"github.com/sysadminsmedia/homebox/backend/internal/core/currencies"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
)

type AllServices struct {
	User                 *UserService
	Group                *GroupService
	Commercial           *CommercialService
	Entities             *EntityService
	BackgroundService    *BackgroundService
	Exports              *ExportService
	HostedSessions       *HostedSessionService
	AppKeys              *AppKeyService
	Subscription         *SubscriptionService
	Restore              *RestoreService
	MaintenanceReminders *MaintenanceReminderService
	// PersonalDataConsent asks the cabinet's repeat-consent status endpoint.
	// It is nil unless the hosted gate is configured.
	PersonalDataConsent *PersonalDataConsentService
	Currencies          *currencies.CurrencyRegistry
}

type OptionsFunc func(*options)

type options struct {
	autoIncrementAssetID  bool
	currencies            []currencies.Currency
	notifierConfig        *config.NotifierConf
	bus                   *eventbus.EventBus
	db                    *ent.Client
	storage               config.Storage
	pubSubConn            string
	dialect               string
	exportQueue           config.ExportQueueConfig
	mailer                *mailer.Mailer
	personalDataConsent   *PersonalDataConsentSettings
	maintenanceReminders  MaintenanceReminderSettings
	offlineEpochFile      string
	offlineRequireJournal bool
	offlineReplayWindow   time.Duration
}

func WithAutoIncrementAssetID(v bool) func(*options) {
	return func(o *options) {
		o.autoIncrementAssetID = v
	}
}

func WithCurrencies(v []currencies.Currency) func(*options) {
	return func(o *options) {
		o.currencies = v
	}
}

func WithNotifierConfig(v *config.NotifierConf) func(*options) {
	return func(o *options) {
		if v != nil {
			o.notifierConfig = v
		}
	}
}

// WithExportPlumbing wires the dependencies the ExportService needs to dump
// raw SQL through the ent client and to publish job messages.
func WithExportPlumbing(bus *eventbus.EventBus, db *ent.Client, storage config.Storage, pubSubConn, dialect string) func(*options) {
	return func(o *options) {
		o.bus = bus
		o.db = db
		o.storage = storage
		o.pubSubConn = pubSubConn
		o.dialect = dialect
	}
}

// WithPersonalDataConsent enables the hosted repeat-personal-data-consent
// gate with the cabinet status settings.
func WithPersonalDataConsent(v PersonalDataConsentSettings) func(*options) {
	return func(o *options) {
		o.personalDataConsent = &v
	}
}

// WithMaintenanceReminders configures the hosted morning maintenance email
// summary worker: shared deployment timezone, public link base, core mailer
// and read-only identity provider client.
func WithMaintenanceReminders(v MaintenanceReminderSettings) func(*options) {
	return func(o *options) {
		o.maintenanceReminders = v
	}
}

// WithExportQueue sets the instance-wide export worker and waiting limits.
// Zero fields keep New's production defaults.
func WithExportQueue(cfg config.ExportQueueConfig) func(*options) {
	return func(o *options) {
		if cfg.Running > 0 {
			o.exportQueue.Running = cfg.Running
		}
		if cfg.Waiting > 0 {
			o.exportQueue.Waiting = cfg.Waiting
		}
	}
}

// WithOfflineEpochFile configures the self-host operator-managed replay epoch
// marker outside the database backup scope.
func WithOfflineEpochFile(path string) func(*options) {
	return func(o *options) {
		o.offlineEpochFile = path
	}
}

// WithOfflineJournalRequired makes hosted offline writes fail closed unless
// the independent replay journal is attached. Production cloud startup enables
// it; reduced test harnesses without a journal keep the working mirror.
func WithOfflineJournalRequired(required bool) func(*options) {
	return func(o *options) {
		o.offlineRequireJournal = required
	}
}

// WithOfflineReplayWindow overrides the default 30-day replay receipt window.
func WithOfflineReplayWindow(window time.Duration) func(*options) {
	return func(o *options) {
		if window > 0 {
			o.offlineReplayWindow = window
		}
	}
}

// WithMailer hands the SMTP mailer to services that send mail (currently only
// password reset). A nil or unconfigured mailer disables those code paths
// rather than panicking.
func WithMailer(m *mailer.Mailer) func(*options) {
	return func(o *options) {
		o.mailer = m
	}
}

// defaultNotifierConf returns a NotifierConf with safe defaults matching the conf tags.
// This ensures SSRF protections are enabled when WithNotifierConfig is not provided.
func defaultNotifierConf() *config.NotifierConf {
	return &config.NotifierConf{
		BlockBogonNets:     true,                                       // default:true per conf tag
		BlockCloudMetadata: true,                                       // default:true per conf tag
		Dns64Nets:          []string{"64:ff9b::/96", "64:ff9b:1::/48"}, // default per conf tag
	}
}

func New(repos *repo.AllRepos, opts ...OptionsFunc) *AllServices {
	if repos == nil {
		panic("repos cannot be nil")
	}

	defaultCurrencies, err := currencies.CollectionCurrencies(
		currencies.CollectDefaults(),
	)
	if err != nil {
		panic("failed to collect default currencies")
	}

	options := &options{
		autoIncrementAssetID: true,
		currencies:           defaultCurrencies,
		notifierConfig:       defaultNotifierConf(),
		exportQueue:          config.ExportQueueConfig{Running: 1, Waiting: 10},
	}

	for _, opt := range opts {
		opt(options)
	}

	hostedSessions := newHostedSessionService(repos)
	restore := newRestoreService(repos)

	var personalDataConsent *PersonalDataConsentService
	if options.personalDataConsent != nil {
		personalDataConsent = NewPersonalDataConsentService(*options.personalDataConsent)
	}

	group := &GroupService{
		repos:                 repos,
		hostedSessions:        hostedSessions,
		restore:               restore,
		offlineEpochFile:      options.offlineEpochFile,
		offlineRequireJournal: options.offlineRequireJournal,
		autoIncrementAssetID:  options.autoIncrementAssetID,
		offlineReplayWindow:   options.offlineReplayWindow,
	}
	appKeys := newAppKeyService(repos, group)
	maintenanceReminders := newMaintenanceReminderService(repos, group, restore, options.maintenanceReminders)

	allServices := &AllServices{
		User:       &UserService{repos: repos, mailer: options.mailer, hostedSessions: hostedSessions},
		Group:      group,
		Commercial: &CommercialService{repos: repos},
		Entities: &EntityService{
			repo:                 repos,
			autoIncrementAssetID: options.autoIncrementAssetID,
		},
		BackgroundService: &BackgroundService{
			repos:          repos,
			latest:         Latest{},
			notifierConfig: options.notifierConfig,
		},
		HostedSessions:       hostedSessions,
		AppKeys:              appKeys,
		Restore:              restore,
		MaintenanceReminders: maintenanceReminders,
		PersonalDataConsent:  personalDataConsent,
		Exports: &ExportService{
			hostedSessions: hostedSessions,
			appKeys:        appKeys,
			restore:        restore,
			db:             options.db,
			repos:          repos,
			bus:            options.bus,
			storage:        options.storage,
			pubSubConn:     options.pubSubConn,
			dialect:        options.dialect,
			queue:          options.exportQueue,
			wake:           make(chan struct{}, 1),
		},
		Currencies: currencies.NewCurrencyService(options.currencies),
	}
	group.personalDataConsent = func() *PersonalDataConsentService {
		return allServices.PersonalDataConsent
	}
	return allServices
}
