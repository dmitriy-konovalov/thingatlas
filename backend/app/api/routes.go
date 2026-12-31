package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hay-kot/httpkit/errchain"
	httpSwagger "github.com/swaggo/http-swagger/v2" // http-swagger middleware
	"github.com/sysadminsmedia/homebox/backend/app/api/handlers/debughandlers"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/app/api/providers"
	docs "github.com/sysadminsmedia/homebox/backend/app/api/static/docs"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authroles"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/analyticsconsent"
)

const prefix = "/api"

var (
	ErrDir = errors.New("path is dir")

	//go:embed all:static/public/*
	public embed.FS
)

func (a *app) debugRouter() *http.ServeMux {
	dbg := http.NewServeMux()
	debughandlers.New(dbg)

	return dbg
}

// swaggerDocHandler serves the OpenAPI document, rewriting its `host` so the
// Swagger UI's "Base URL" reflects the instance actually being used rather than
// a value baked in at build time.
//
// That host is the target of every "Try it out" request the Swagger UI issues,
// Authorization header included, and this route is unauthenticated. Honoring a
// raw X-Forwarded-Host therefore let any unauthenticated client mint a spec
// pointing wherever they liked; behind a cache that does not key on that header,
// the poisoned document would then be served to operators. Defer to
// SecureBaseURL, which prefers the operator's configured hostname and accepts
// X-Forwarded-Host only under TrustProxy, and only after validation. The
// fallback is r.Host, which caches already key on.
func (a *app) swaggerDocHandler(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if trusted := v1.SecureBaseURL(r, &a.conf.Options); trusted != "" {
		if u, err := url.Parse(trusted); err == nil && u.Host != "" {
			host = u.Host
		}
	}

	spec := *docs.SwaggerInfo
	spec.Host = host
	doc := spec.ReadDoc()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(doc))
}

// registerRoutes registers all the routes for the API
func (a *app) mountRoutes(r *chi.Mux, chain *errchain.ErrChain, repos *repo.AllRepos) {
	registerMimes()
	a.wireHostedClients()
	a.mountCloudRoutes(r, chain)
	cloud := a.conf.Cloud.Enabled

	r.Get("/swagger/doc.json", a.swaggerDocHandler)

	r.Get("/swagger/*", httpSwagger.Handler(
		httpSwagger.URL("/swagger/doc.json"),
	))

	// =========================================================================
	// API Version 1

	v1Ctrl := v1.NewControllerV1(
		a.services,
		a.repos,
		a.bus,
		a.conf,
		v1.WithMaxUploadSize(a.conf.Web.MaxUploadSize),
		v1.WithMaxImportSize(a.conf.Web.MaxImportSize),
		v1.WithMaxParseMemory(a.conf.Web.MaxParseMemory),
		v1.WithRegistration(a.conf.Options.AllowRegistration && !cloud),
		v1.WithSecureCookies(cloud),
		v1.WithDemoStatus(a.conf.Demo), // Disable Password Change in Demo Mode
		v1.WithURL(fmt.Sprintf("%s:%s", a.conf.Web.Host, a.conf.Web.Port)),
	)

	r.Route(prefix+"/v1", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case cloud:
					w.Header().Set("Cache-Control", "no-store")
				case strings.HasPrefix(r.URL.Path, "/api/v1/offline/"):
					w.Header().Set("Cache-Control", "no-store")
				default:
					w.Header().Set("X-ThingAtlas-Offline-Cache", "allowed")
				}
				next.ServeHTTP(w, r)
			})
		})

		r.Get("/status", chain.ToHandlerFunc(v1Ctrl.HandleBase(func() bool { return true }, v1.Build{
			Version:   version,
			Commit:    commit,
			BuildTime: buildTime,
		})))

		r.Get("/currencies", chain.ToHandlerFunc(v1Ctrl.HandleCurrency()))

		providers := []v1.AuthProvider{
			providers.NewLocalProvider(a.services.User),
		}

		r.Post("/users/register", chain.ToHandlerFunc(v1Ctrl.HandleUserRegistration(), a.mwRegisterRateLimit))
		r.Post("/users/login", chain.ToHandlerFunc(v1Ctrl.HandleAuthLogin(providers...), a.mwAuthRateLimit))
		r.Post("/users/forgot-password", chain.ToHandlerFunc(v1Ctrl.HandleForgotPassword(), a.mwAuthRateLimit))
		r.Post("/users/reset-password", chain.ToHandlerFunc(v1Ctrl.HandleResetPassword(), a.mwAuthRateLimit))

		if a.conf.OIDC.Enabled {
			r.Get("/users/login/oidc", chain.ToHandlerFunc(v1Ctrl.HandleOIDCLogin(), a.mwAuthRateLimit))
			r.Get("/users/login/oidc/callback", chain.ToHandlerFunc(v1Ctrl.HandleOIDCCallback(), a.mwAuthRateLimit))
		}
		if a.conf.OIDC.Enabled && a.conf.Cloud.Enabled {
			// The provider calls this endpoint without a user session. The
			// signed logout token is the credential.
			r.Post("/users/login/oidc/backchannel-logout", chain.ToHandlerFunc(v1Ctrl.HandleOIDCBackchannelLogout()))
		}

		// Addressed invitation links open and resume without an authenticated
		// session. The continuation handle, not the invitation credential, is
		// what crosses the cabinet registration flow.
		r.Get("/groups/invitations/continue", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationContinue(), a.mwAuthRateLimit))
		r.Get("/groups/invitations/resume", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationResume(), a.mwAuthRateLimit))

		accountMW := []errchain.Middleware{
			a.mwAuthToken,
			a.mwRoles(RoleModeOr, authroles.RoleUser.String()),
		}
		// Membership changes and collection creation are writes that must wait
		// for the same restore reconciliation as collection content, even
		// though they use the account-scoped middleware.
		accountWriteMW := slices.Concat(accountMW, []errchain.Middleware{a.mwRestoreWrites})
		selectedTenantMW := []errchain.Middleware{a.mwAuthToken, a.mwTenant, a.mwRoles(RoleModeOr, authroles.RoleUser.String()), a.mwRestoreWrites}
		tenantMW := slices.Concat(selectedTenantMW, []errchain.Middleware{a.mwVerifiedCollection})
		userMW := slices.Concat(tenantMW, []errchain.Middleware{a.mwActiveCollection})

		// ownerMW additionally requires role=owner on the tenant collection.
		// Use it for anything that administers the collection itself rather
		// than its contents — an invited member must not be able to rename,
		// re-share, or delete a collection they were merely given access to.
		ownerMW := slices.Concat(tenantMW, []errchain.Middleware{a.mwGroupOwner})
		activeOwnerMW := slices.Concat(ownerMW, []errchain.Middleware{a.mwActiveCollection})
		// Journaled owner operations record with the exclusive issuance
		// fence, so they must not already hold the read fence from
		// mwVerifiedCollection. They recheck the collection through the
		// service before writing.
		revokeMW := slices.Concat(selectedTenantMW, []errchain.Middleware{a.mwGroupOwner})

		// Self-host retains its original tenant resolution on account endpoints.
		if !cloud {
			accountMW = tenantMW
		}

		// WebSockets fence each actual frame write rather than locking the
		// collection for the lifetime of the connection.
		wsMW := slices.Concat([]errchain.Middleware{a.mwAllowQuerySessionToken}, selectedTenantMW, []errchain.Middleware{a.mwActiveCollection})
		r.Get("/ws/events", chain.ToHandlerFunc(v1Ctrl.HandleCacheWS(), wsMW...))

		// Offline PWA routes use only an explicit path collection and an
		// interactive session; they are deliberately outside the App-key/MCP
		// allowlist and every response stays no-store.
		offlineMW := []errchain.Middleware{
			a.mwOfflinePolicy,
			a.mwOfflineOutcomes,
			a.mwOfflineRequestShape,
			a.mwAuthToken,
			a.mwOfflineSessionAuth,
			a.mwRoles(RoleModeOr, authroles.RoleUser.String()),
			a.mwOfflineCollection,
		}
		r.Get("/offline/collections/{collectionId}/snapshot", chain.ToHandlerFunc(v1Ctrl.HandleOfflineCollectionSnapshot(), offlineMW...))
		r.Get("/offline/collections/{collectionId}/files/{fileId}", chain.ToHandlerFunc(v1Ctrl.HandleOfflineCollectionFile(), offlineMW...))
		r.Get("/offline/collections/{collectionId}/backup-kit.csv", chain.ToHandlerFunc(v1Ctrl.HandleOfflineBackupKitCSV(), offlineMW...))
		r.Post("/offline/collections/{collectionId}/backup-kit.zip", chain.ToHandlerFunc(v1Ctrl.HandleOfflineBackupKitZIP(), offlineMW...))
		offlineCommandMW := []errchain.Middleware{
			a.mwOfflinePolicy,
			a.mwOfflineOutcomes,
			a.mwOfflineCommandShape,
			a.mwOfflineRequestShape,
			a.mwAuthToken,
			a.mwOfflineSessionAuth,
			a.mwRoles(RoleModeOr, authroles.RoleUser.String()),
			a.mwOfflineCollection,
		}
		r.Post("/offline/collections/{collectionId}/commands", chain.ToHandlerFunc(v1Ctrl.HandleOfflineCollectionCommand(), offlineCommandMW...))
		offlineAttachmentMW := []errchain.Middleware{
			a.mwOfflinePolicy,
			a.mwOfflineOutcomes,
			a.mwOfflineAttachmentShape,
			a.mwOfflineRequestShape,
			a.mwAuthToken,
			a.mwOfflineSessionAuth,
			a.mwRoles(RoleModeOr, authroles.RoleUser.String()),
			a.mwOfflineCollection,
		}
		r.Post("/offline/collections/{collectionId}/attachments", chain.ToHandlerFunc(v1Ctrl.HandleOfflineCollectionAttachmentCommand(), offlineAttachmentMW...))

		// User management endpoints
		verifiedAccountMW := slices.Concat(accountMW, []errchain.Middleware{a.mwVerifiedAccountCollections})
		r.Get("/users/self", chain.ToHandlerFunc(v1Ctrl.HandleUserSelf(), verifiedAccountMW...))
		if cloud {
			// Owner-wide usage and current subscription do not depend on the
			// selected collection, so the routes deliberately use the account
			// scope only.
			r.Get("/users/self/commercial-usage", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfCommercialUsage(), accountMW...))
			r.Get("/users/self/subscription", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfSubscription(), accountMW...))
			// Hosted App keys are managed by an interactive session only; the
			// App-key route allowlist refuses them on these management routes.
			r.Get("/users/self/app-keys", chain.ToHandlerFunc(v1Ctrl.HandleUserAppKeysList(), accountMW...))
			r.Post("/users/self/app-keys", chain.ToHandlerFunc(v1Ctrl.HandleUserAppKeyCreate(), accountMW...))
			r.Delete("/users/self/app-keys/{id}", chain.ToHandlerFunc(v1Ctrl.HandleUserAppKeyDelete(), accountMW...))
		}
		r.Put("/users/self", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfUpdate(), accountMW...))
		r.Delete("/users/self", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfDelete(), accountMW...))
		r.Get("/users/self/settings", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfSettingsGet(), accountMW...))
		r.Put("/users/self/settings", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfSettingsUpdate(), accountMW...))
		r.Post("/users/logout", chain.ToHandlerFunc(v1Ctrl.HandleAuthLogout(), accountMW...))
		r.Post("/users/logout/all", chain.ToHandlerFunc(v1Ctrl.HandleAuthLogoutAll(), accountMW...))
		r.Get("/users/refresh", chain.ToHandlerFunc(v1Ctrl.HandleAuthRefresh(), accountMW...))
		r.Put("/users/self/change-password", chain.ToHandlerFunc(v1Ctrl.HandleUserSelfChangePassword(), accountMW...))

		// User API keys (static tokens that authenticate as the owning user)
		if !cloud {
			r.Get("/users/self/api-keys", chain.ToHandlerFunc(v1Ctrl.HandleUserAPIKeysList(), userMW...))
			r.Post("/users/self/api-keys", chain.ToHandlerFunc(v1Ctrl.HandleUserAPIKeyCreate(), userMW...))
			r.Delete("/users/self/api-keys/{id}", chain.ToHandlerFunc(v1Ctrl.HandleUserAPIKeyDelete(), userMW...))
		}

		// Group management endpoints
		r.Get("/groups/all", chain.ToHandlerFunc(v1Ctrl.HandleGroupsGetAll(), verifiedAccountMW...))
		r.Get("/groups", chain.ToHandlerFunc(v1Ctrl.HandleGroupGet(), tenantMW...))
		r.Put("/groups", chain.ToHandlerFunc(v1Ctrl.HandleGroupUpdate(), activeOwnerMW...))
		if cloud {
			r.Post("/groups", chain.ToHandlerFunc(v1Ctrl.HandleGroupCreate(), accountWriteMW...))
			// Hosted collection notifications expose only the managed
			// maintenance email summary setting to the owner with ordinary
			// access. Self-hosted installations keep their existing notifiers.
			r.Get("/groups/notifications", chain.ToHandlerFunc(v1Ctrl.HandleGroupNotificationSettingsGet(), activeOwnerMW...))
			r.Put("/groups/notifications", chain.ToHandlerFunc(v1Ctrl.HandleGroupNotificationSettingsUpdate(), activeOwnerMW...))
			// The owner manages their own closure without an operator. These
			// paths stay open while the collection is closing, but not after
			// early deletion is confirmed.
			r.Post("/groups/closure", chain.ToHandlerFunc(v1Ctrl.HandleGroupClosureOpen(), revokeMW...))
			r.Delete("/groups/closure", chain.ToHandlerFunc(v1Ctrl.HandleGroupClosureCancel(), revokeMW...))
			// Only the owner can give up the rest of an active export window.
			// The background sweep then finalizes the collection.
			r.Post("/groups/deletion-confirmation", chain.ToHandlerFunc(v1Ctrl.HandleGroupDeletionConfirmation(), revokeMW...))
		} else {
			r.Post("/groups", chain.ToHandlerFunc(v1Ctrl.HandleGroupCreate(), userMW...))
			r.Delete("/groups", chain.ToHandlerFunc(v1Ctrl.HandleGroupDelete(), ownerMW...))
		}

		activeOrOwnerMW := userMW
		if cloud {
			activeOrOwnerMW = slices.Concat(tenantMW, []errchain.Middleware{a.mwActiveCollectionOrOwner})
		}
		r.Get("/groups/members", chain.ToHandlerFunc(v1Ctrl.HandleGroupMembersGetAll(), activeOrOwnerMW...))
		// Owners must be able to retry a revocation while the scope is closed.
		r.Delete("/groups/members/{user_id}", chain.ToHandlerFunc(v1Ctrl.HandleGroupMemberRemove(), revokeMW...))

		r.Get("/groups/invitations", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationsGetAll(), activeOrOwnerMW...))
		// Invitation writes journal their revocation/use before applying it, so
		// they must not hold the collection issuance fence across the handler.
		// They recheck the verified collection through the service instead.
		activeOwnerWriteMW := slices.Concat(revokeMW, []errchain.Middleware{a.mwActiveCollection})
		r.Post("/groups/invitations", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationsCreate(), activeOwnerWriteMW...))
		r.Delete("/groups/invitations/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationsDelete(), revokeMW...))
		r.Post("/groups/invitations/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationsAccept(), accountWriteMW...))
		r.Post("/groups/invitations/{id}/accept", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationAcceptBound(), accountWriteMW...))
		// An operator-prepared collection is claimed only by this explicit
		// owner action; the automatic post-sign-in acceptance path never calls it.
		r.Post("/groups/invitations/{id}/confirm", chain.ToHandlerFunc(v1Ctrl.HandleGroupInvitationConfirmPreparation(), accountWriteMW...))

		// Collection export/import (group-scoped)
		r.Post("/group/exports", chain.ToHandlerFunc(v1Ctrl.HandleExportsCreate(), activeOrOwnerMW...))
		r.Get("/group/exports", chain.ToHandlerFunc(v1Ctrl.HandleExportsList(), activeOrOwnerMW...))
		r.Get("/group/exports/{id}", chain.ToHandlerFunc(v1Ctrl.HandleExportGet(), activeOrOwnerMW...))
		r.Get("/group/exports/{id}/download", chain.ToHandlerFunc(v1Ctrl.HandleExportDownload(), activeOrOwnerMW...))
		r.Delete("/group/exports/{id}", chain.ToHandlerFunc(v1Ctrl.HandleExportDelete(), activeOrOwnerMW...))
		r.Post("/group/import", chain.ToHandlerFunc(v1Ctrl.HandleCollectionImport(), userMW...))

		r.Get("/groups/statistics", chain.ToHandlerFunc(v1Ctrl.HandleGroupStatistics(), userMW...))
		r.Get("/groups/statistics/purchase-price", chain.ToHandlerFunc(v1Ctrl.HandleGroupStatisticsPriceOverTime(), userMW...))
		r.Get("/groups/statistics/locations", chain.ToHandlerFunc(v1Ctrl.HandleGroupStatisticsLocations(), userMW...))
		r.Get("/groups/statistics/tags", chain.ToHandlerFunc(v1Ctrl.HandleGroupStatisticsTags(), userMW...))

		// Action endpoints
		r.Post("/actions/ensure-asset-ids", chain.ToHandlerFunc(v1Ctrl.HandleEnsureAssetID(), userMW...))
		r.Post("/actions/zero-item-time-fields", chain.ToHandlerFunc(v1Ctrl.HandleItemDateZeroOut(), userMW...))
		r.Post("/actions/ensure-import-refs", chain.ToHandlerFunc(v1Ctrl.HandleEnsureImportRefs(), userMW...))
		r.Post("/actions/set-primary-photos", chain.ToHandlerFunc(v1Ctrl.HandleSetPrimaryPhotos(), userMW...))
		r.Post("/actions/create-missing-thumbnails", chain.ToHandlerFunc(v1Ctrl.HandleCreateMissingThumbnails(), userMW...))
		r.Post("/actions/wipe-inventory", chain.ToHandlerFunc(v1Ctrl.HandleWipeInventory(), userMW...))

		// Tags endpoints
		r.Get("/tags", chain.ToHandlerFunc(v1Ctrl.HandleTagsGetAll(), userMW...))
		r.Post("/tags", chain.ToHandlerFunc(v1Ctrl.HandleTagsCreate(), userMW...))
		r.Get("/tags/{id}", chain.ToHandlerFunc(v1Ctrl.HandleTagGet(), userMW...))
		r.Put("/tags/{id}", chain.ToHandlerFunc(v1Ctrl.HandleTagUpdate(), userMW...))
		r.Delete("/tags/{id}", chain.ToHandlerFunc(v1Ctrl.HandleTagDelete(), userMW...))

		// Entity Type endpoints
		r.Get("/entity-types", chain.ToHandlerFunc(v1Ctrl.HandleEntityTypeGetAll(), userMW...))
		r.Post("/entity-types", chain.ToHandlerFunc(v1Ctrl.HandleEntityTypeCreate(), userMW...))
		r.Put("/entity-types/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityTypeUpdate(), userMW...))
		r.Delete("/entity-types/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityTypeDelete(), userMW...))

		// Entity endpoints (primary)
		r.Get("/entities", chain.ToHandlerFunc(v1Ctrl.HandleEntitiesGetAll(), userMW...))
		r.Post("/entities", chain.ToHandlerFunc(v1Ctrl.HandleEntitiesCreate(), userMW...))
		r.Post("/entities/import", chain.ToHandlerFunc(v1Ctrl.HandleEntitiesImport(), userMW...))
		r.Get("/entities/export", chain.ToHandlerFunc(v1Ctrl.HandleEntitiesExport(), userMW...))
		r.Get("/entities/fields", chain.ToHandlerFunc(v1Ctrl.HandleGetAllCustomFieldNames(), userMW...))
		r.Get("/entities/fields/values", chain.ToHandlerFunc(v1Ctrl.HandleGetAllCustomFieldValues(), userMW...))
		r.Get("/entities/tree", chain.ToHandlerFunc(v1Ctrl.HandleLocationTreeQuery(), userMW...))

		r.Get("/entities/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityGet(), userMW...))
		r.Get("/entities/{id}/path", chain.ToHandlerFunc(v1Ctrl.HandleEntityFullPath(), userMW...))
		r.Get("/entities/{id}/history", chain.ToHandlerFunc(v1Ctrl.HandleEntityHistory(), userMW...))
		r.Put("/entities/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityUpdate(), userMW...))
		r.Patch("/entities/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityPatch(), userMW...))
		r.Delete("/entities/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityDelete(), userMW...))
		r.Post("/entities/{id}/duplicate", chain.ToHandlerFunc(v1Ctrl.HandleEntityDuplicate(), userMW...))

		// Entity attachment endpoints
		r.Post("/entities/{id}/attachments", chain.ToHandlerFunc(v1Ctrl.HandleEntityAttachmentCreate(), userMW...))
		r.Post("/entities/{id}/attachments/external", chain.ToHandlerFunc(v1Ctrl.HandleEntityAttachmentExternalCreate(), userMW...))
		r.Put("/entities/{id}/attachments/{attachment_id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityAttachmentUpdate(), userMW...))
		r.Delete("/entities/{id}/attachments/{attachment_id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityAttachmentDelete(), userMW...))

		// Entity maintenance endpoints
		r.Get("/entities/{id}/maintenance", chain.ToHandlerFunc(v1Ctrl.HandleMaintenanceLogGet(), userMW...))
		r.Post("/entities/{id}/maintenance", chain.ToHandlerFunc(v1Ctrl.HandleMaintenanceEntryCreate(), userMW...))

		r.Get("/assets/{id}", chain.ToHandlerFunc(v1Ctrl.HandleAssetGet(), userMW...))

		// Entity Templates
		r.Get("/templates", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesGetAll(), userMW...))
		r.Post("/templates", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesCreate(), userMW...))
		r.Get("/templates/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesGet(), userMW...))
		r.Put("/templates/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesUpdate(), userMW...))
		r.Delete("/templates/{id}", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesDelete(), userMW...))
		r.Post("/templates/{id}/create-item", chain.ToHandlerFunc(v1Ctrl.HandleEntityTemplatesCreateItem(), userMW...))

		// Maintenance
		r.Get("/maintenance", chain.ToHandlerFunc(v1Ctrl.HandleMaintenanceGetAll(), userMW...))
		r.Put("/maintenance/{id}", chain.ToHandlerFunc(v1Ctrl.HandleMaintenanceEntryUpdate(), userMW...))
		r.Delete("/maintenance/{id}", chain.ToHandlerFunc(v1Ctrl.HandleMaintenanceEntryDelete(), userMW...))

		// Notifiers
		if !cloud {
			r.Get("/notifiers", chain.ToHandlerFunc(v1Ctrl.HandleGetUserNotifiers(), userMW...))
			r.Post("/notifiers", chain.ToHandlerFunc(v1Ctrl.HandleCreateNotifier(), userMW...))
			r.Put("/notifiers/{id}", chain.ToHandlerFunc(v1Ctrl.HandleUpdateNotifier(), userMW...))
			r.Delete("/notifiers/{id}", chain.ToHandlerFunc(v1Ctrl.HandleDeleteNotifier(), userMW...))
			r.Post("/notifiers/test", chain.ToHandlerFunc(v1Ctrl.HandlerNotifierTest(), append(userMW, a.notifierTestLimiter.middleware)...))
			r.Get("/products/search-from-barcode", chain.ToHandlerFunc(v1Ctrl.HandleProductSearchFromBarcode(a.conf.Barcode), userMW...))
		}

		// Asset-Like endpoints
		assetMW := []errchain.Middleware{
			a.mwAuthToken,
			a.mwTenant,
			a.mwRoles(RoleModeOr, authroles.RoleUser.String(), authroles.RoleAttachments.String()),
			a.mwVerifiedCollection,
			a.mwActiveCollection,
		}

		r.Get("/qrcode", chain.ToHandlerFunc(v1Ctrl.HandleGenerateQRCode(), assetMW...))
		attachmentMW := slices.Concat(assetMW, []errchain.Middleware{a.mwRestoreFiles})
		r.Get(
			"/entities/{id}/attachments/{attachment_id}",
			chain.ToHandlerFunc(v1Ctrl.HandleEntityAttachmentGet(), attachmentMW...),
		)

		// Labelmaker
		r.Get("/labelmaker/entity/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGetItemLabel(), userMW...))
		r.Get("/labelmaker/location/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGetLocationLabel(), userMW...))
		r.Get("/labelmaker/item/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGetItemLabel(), userMW...))
		r.Get("/labelmaker/asset/{id}", chain.ToHandlerFunc(v1Ctrl.HandleGetAssetLabel(), userMW...))

		// Reporting Services
		r.Get("/reporting/bill-of-materials", chain.ToHandlerFunc(v1Ctrl.HandleBillOfMaterialsExport(), userMW...))

		// OpenTelemetry proxy endpoint for frontend telemetry (requires auth)
		if a.otel != nil && a.otel.IsEnabled() && a.conf.Otel.ProxyEnabled {
			r.Post("/telemetry", chain.ToHandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
				a.otel.ProxyHandler().ServeHTTP(w, r)
				return nil
			}, userMW...))
		}

		r.NotFound(http.NotFound)
	})

	r.NotFound(chain.ToHandlerFunc(notFoundHandlerWithAnalytics(public, a.conf.Cloud.Enabled, a.hostedAnalyticsHandler())))
}

func registerMimes() {
	err := mime.AddExtensionType(".js", "application/javascript")
	if err != nil {
		panic(err)
	}

	err = mime.AddExtensionType(".mjs", "application/javascript")
	if err != nil {
		panic(err)
	}

	// Browsers expect the install manifest with the standard web app manifest
	// media type. Linux images vary in whether their system mime table knows
	// .webmanifest, so pin it in the process table.
	err = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	if err != nil {
		panic(err)
	}
}

// deploymentThemeCookie tells the pre-render bootstrap which deployment mode
// serves the interface, so the first paint can pick the matching default theme
// without an extra request or a flash of the other theme. It carries no
// credential and only selects a visual default; the backend still decides what
// the mode allows.
const deploymentThemeCookie = "thingatlas-deployment"

func deploymentThemeCookieValue(hosted bool) string {
	if hosted {
		return "hosted"
	}
	return "self-hosted"
}

// servesSPADocument reports whether a request path is handled by the SPA
// document rather than by a file in the embedded build. The deployment hint
// belongs only on the document: static assets stay cacheable.
func servesSPADocument(staticFS fs.FS, requestedPath string) bool {
	file, err := staticFS.Open(path.Join("static/public", requestedPath))
	if err != nil {
		return true
	}
	defer func() { _ = file.Close() }()

	stat, err := file.Stat()
	if err != nil || stat.IsDir() {
		return true
	}

	return false
}

// notFoundHandler perform the main logic around handling the internal SPA embed and ensuring that
// the client side routing is handled correctly.
func notFoundHandler(staticFS fs.FS, hosted bool) errchain.HandlerFunc {
	return notFoundHandlerWithAnalytics(staticFS, hosted, nil)
}

// notFoundHandlerWithAnalytics additionally resolves the hosted analytics
// consent into the SPA document. Standalone mode and a nil resolver leave the
// document unchanged.
func notFoundHandlerWithAnalytics(staticFS fs.FS, hosted bool, analytics *analyticsconsent.Handler) errchain.HandlerFunc {
	tryRead := func(fs fs.FS, prefix, requestedPath string, w http.ResponseWriter) error {
		f, err := fs.Open(path.Join(prefix, requestedPath))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()

		stat, _ := f.Stat()
		if stat.IsDir() {
			return ErrDir
		}

		contentType := mime.TypeByExtension(filepath.Ext(requestedPath))
		w.Header().Set("Content-Type", contentType)
		_, err = io.Copy(w, f)
		return err
	}
	readDocument := func(fs fs.FS) ([]byte, error) {
		file, err := fs.Open(path.Join("static/public", "index.html"))
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		return io.ReadAll(file)
	}

	return func(w http.ResponseWriter, r *http.Request) error {
		if servesSPADocument(staticFS, r.URL.Path) {
			http.SetCookie(w, &http.Cookie{
				Name:     deploymentThemeCookie,
				Value:    deploymentThemeCookieValue(hosted),
				Path:     "/",
				SameSite: http.SameSiteLaxMode,
			})
			resolution := analyticsconsent.Resolution{}
			if analytics != nil {
				resolution = analytics.Resolve(r)
			}
			if resolution.NoStore {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Add("Vary", "Cookie")
			}
			for _, cookie := range resolution.ClearCookies {
				w.Header().Add("Set-Cookie", cookie)
			}
			document, err := readDocument(staticFS)
			if err != nil {
				return err
			}
			document = analyticsconsent.InjectDocument(document, resolution)
			w.Header().Set("Content-Type", mime.TypeByExtension(".html"))
			_, err = w.Write(document)
			return err
		}

		return tryRead(staticFS, "static/public", r.URL.Path, w)
	}
}
