/* post-processed by ./scripts/process-types.go */
/* eslint-disable */
/* tslint:disable */
// @ts-nocheck
/*
 * ---------------------------------------------------------------
 * ## THIS FILE WAS GENERATED VIA SWAGGER-TYPESCRIPT-API        ##
 * ##                                                           ##
 * ## AUTHOR: acacode                                           ##
 * ## SOURCE: https://github.com/acacode/swagger-typescript-api ##
 * ---------------------------------------------------------------
 */

export enum UsergroupRole {
  DefaultRole = "user",
  RoleUser = "user",
  RoleOwner = "owner",
}

export enum TemplatefieldType {
  TypeText = "text",
  TypeNumber = "number",
  TypeBoolean = "boolean",
  TypeTime = "time",
}

export enum MaintenanceFilterStatus {
  MaintenanceFilterStatusScheduled = "scheduled",
  MaintenanceFilterStatusCompleted = "completed",
  MaintenanceFilterStatusBoth = "both",
}

export enum HistorySource {
  HistorySourceWeb = "web",
  HistorySourceAPI = "api",
  HistorySourceMCP = "mcp",
  HistorySourceOffline = "offline",
  HistorySourceImport = "import",
  HistorySourceSystem = "system",
}

export enum HistoryKind {
  HistoryKindCreated = "created",
  HistoryKindMoved = "moved",
  HistoryKindUpdated = "updated",
  HistoryKindImported = "imported",
  HistoryKindDuplicated = "duplicated",
}

export enum HistoryActorKind {
  HistoryActorUser = "user",
  HistoryActorSystem = "system",
}

export enum EntityPathType {
  EntityPathTypeLocation = "location",
  EntityPathTypeItem = "item",
}

export enum CommercialStatus {
  CommercialStatusUnconfirmed = "unconfirmed",
  CommercialStatusActive = "active",
  CommercialStatusInactive = "inactive",
}

export enum ClosureState {
  ClosureOpen = "open",
  ClosureExpired = "expired",
  ClosureCancelled = "cancelled",
}

export enum AppKeyAccess {
  AppKeyAccessRead = "read",
  AppKeyAccessWrite = "write",
}

export enum OfflinecommandreceiptStatus {
  DefaultStatus = "applied",
  StatusApplied = "applied",
  StatusUnchanged = "unchanged",
  StatusClosed = "closed",
}

export enum McpbatchcommandStatus {
  DefaultStatus = "previewed",
  StatusPreviewed = "previewed",
  StatusApplying = "applying",
  StatusApplied = "applied",
}

export enum HostedmaintenancereminderStatus {
  DefaultStatus = "sending",
  StatusSending = "sending",
  StatusRetryable = "retryable",
  StatusAccepted = "accepted",
  StatusUnknown = "unknown",
  StatusFailed = "failed",
  StatusSkipped = "skipped",
}

export enum ExportStatus {
  DefaultStatus = "pending",
  StatusPending = "pending",
  StatusRunning = "running",
  StatusCompleted = "completed",
  StatusFailed = "failed",
}

export enum ExportOrigin {
  OriginRest = "rest",
  OriginMcp = "mcp",
}

export enum ExportKind {
  DefaultKind = "export",
  KindExport = "export",
  KindImport = "import",
}

export enum EntityhistoryeventSource {
  SourceWeb = "web",
  SourceAPI = "api",
  SourceMcp = "mcp",
  SourceOffline = "offline",
  SourceImport = "import",
  SourceSystem = "system",
}

export enum EntityhistoryeventKind {
  KindCreated = "created",
  KindMoved = "moved",
  KindUpdated = "updated",
  KindImported = "imported",
  KindDuplicated = "duplicated",
}

export enum EntityhistoryeventActorKind {
  ActorKindUser = "user",
  ActorKindSystem = "system",
}

export enum EntityfieldType {
  TypeText = "text",
  TypeNumber = "number",
  TypeBoolean = "boolean",
  TypeTime = "time",
}

export enum AuthrolesRole {
  DefaultRole = "user",
  RoleAdmin = "admin",
  RoleUser = "user",
  RoleAttachments = "attachments",
}

export enum AttachmentType {
  DefaultType = "attachment",
  TypePhoto = "photo",
  TypeManual = "manual",
  TypeWarranty = "warranty",
  TypeAttachment = "attachment",
  TypeReceipt = "receipt",
  TypeThumbnail = "thumbnail",
}

export enum AppkeycollectionAccess {
  AccessRead = "read",
  AccessWrite = "write",
}

export interface CurrenciesCurrency {
  code: string;
  decimals: number;
  local: string;
  name: string;
  symbol: string;
}

export interface EntAPIKey {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the APIKeyQuery when eager-loading is set.
   */
  edges: EntAPIKeyEdges;
  /** ExpiresAt holds the value of the "expires_at" field. */
  expires_at: string;
  /** ID of the ent. */
  id: string;
  /** LastUsedAt holds the value of the "last_used_at" field. */
  last_used_at: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntAPIKeyEdges {
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntAppKey {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the AppKeyQuery when eager-loading is set.
   */
  edges: EntAppKeyEdges;
  /** ExpiresAt holds the value of the "expires_at" field. */
  expires_at: string;
  /** ID of the ent. */
  id: string;
  /** Issuer holds the value of the "issuer" field. */
  issuer: string;
  /** LastUsedAt holds the value of the "last_used_at" field. */
  last_used_at: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** RevokedAt holds the value of the "revoked_at" field. */
  revoked_at: string;
  /** RevokedReason holds the value of the "revoked_reason" field. */
  revoked_reason: string;
  /** Subject holds the value of the "subject" field. */
  subject: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntAppKeyCollection {
  /** Access holds the value of the "access" field. */
  access: AppkeycollectionAccess;
  /** AppKeyID holds the value of the "app_key_id" field. */
  app_key_id: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the AppKeyCollectionQuery when eager-loading is set.
   */
  edges: EntAppKeyCollectionEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntAppKeyCollectionEdges {
  /** AppKey holds the value of the app_key edge. */
  app_key: EntAppKey;
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntAppKeyEdges {
  /** Collections holds the value of the collections edge. */
  collections: EntAppKeyCollection[];
  /** McpBatchCommands holds the value of the mcp_batch_commands edge. */
  mcp_batch_commands: EntMCPBatchCommand[];
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntAttachment {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the AttachmentQuery when eager-loading is set.
   */
  edges: EntAttachmentEdges;
  /** ID of the ent. */
  id: string;
  /** MimeType holds the value of the "mime_type" field. */
  mime_type: string;
  /** Path holds the value of the "path" field. */
  path: string;
  /** Primary holds the value of the "primary" field. */
  primary: boolean;
  /** Title holds the value of the "title" field. */
  title: string;
  /** Type holds the value of the "type" field. */
  type: AttachmentType;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntAttachmentEdges {
  /** Entity holds the value of the entity edge. */
  entity: EntEntity;
  /** Thumbnail holds the value of the thumbnail edge. */
  thumbnail: EntAttachment;
}

export interface EntAuthRoles {
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the AuthRolesQuery when eager-loading is set.
   */
  edges: EntAuthRolesEdges;
  /** ID of the ent. */
  id: number;
  /** Role holds the value of the "role" field. */
  role: AuthrolesRole;
}

export interface EntAuthRolesEdges {
  /** Token holds the value of the token edge. */
  token: EntAuthTokens;
}

export interface EntAuthTokens {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the AuthTokensQuery when eager-loading is set.
   */
  edges: EntAuthTokensEdges;
  /** ExpiresAt holds the value of the "expires_at" field. */
  expires_at: string;
  /** ID of the ent. */
  id: string;
  /** SessionID holds the value of the "session_id" field. */
  session_id: string;
  /** Token holds the value of the "token" field. */
  token: number[];
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntAuthTokensEdges {
  /** Roles holds the value of the roles edge. */
  roles: EntAuthRoles;
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntEntity {
  /** Archived holds the value of the "archived" field. */
  archived: boolean;
  /** AssetID holds the value of the "asset_id" field. */
  asset_id: number;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the EntityQuery when eager-loading is set.
   */
  edges: EntEntityEdges;
  /** ID of the ent. */
  id: string;
  /** ImportRef holds the value of the "import_ref" field. */
  import_ref: string;
  /** Insured holds the value of the "insured" field. */
  insured: boolean;
  /** LifetimeWarranty holds the value of the "lifetime_warranty" field. */
  lifetime_warranty: boolean;
  /** Manufacturer holds the value of the "manufacturer" field. */
  manufacturer: string;
  /** ModelNumber holds the value of the "model_number" field. */
  model_number: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** Notes holds the value of the "notes" field. */
  notes: string;
  /** PurchaseDate holds the value of the "purchase_date" field. */
  purchase_date: Date | string;
  /** PurchaseFrom holds the value of the "purchase_from" field. */
  purchase_from: string;
  /** PurchasePrice holds the value of the "purchase_price" field. */
  purchase_price: number;
  /** Quantity holds the value of the "quantity" field. */
  quantity: number;
  /** SerialNumber holds the value of the "serial_number" field. */
  serial_number: string;
  /** SoldDate holds the value of the "sold_date" field. */
  sold_date: Date | string;
  /** SoldNotes holds the value of the "sold_notes" field. */
  sold_notes: string;
  /** SoldPrice holds the value of the "sold_price" field. */
  sold_price: number;
  /** SoldTo holds the value of the "sold_to" field. */
  sold_to: string;
  /** SyncChildEntityLocations holds the value of the "sync_child_entity_locations" field. */
  sync_child_entity_locations: boolean;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** WarrantyDetails holds the value of the "warranty_details" field. */
  warranty_details: string;
  /** WarrantyExpires holds the value of the "warranty_expires" field. */
  warranty_expires: string;
}

export interface EntEntityEdges {
  /** Attachments holds the value of the attachments edge. */
  attachments: EntAttachment[];
  /** Children holds the value of the children edge. */
  children: EntEntity[];
  /** EntityType holds the value of the entity_type edge. */
  entity_type: EntEntityType;
  /** Fields holds the value of the fields edge. */
  fields: EntEntityField[];
  /** Group holds the value of the group edge. */
  group: EntGroup;
  /** Location holds the value of the location edge. */
  location: EntEntity;
  /** LocationEntities holds the value of the location_entities edge. */
  location_entities: EntEntity[];
  /** MaintenanceEntries holds the value of the maintenance_entries edge. */
  maintenance_entries: EntMaintenanceEntry[];
  /** Parent holds the value of the parent edge. */
  parent: EntEntity;
  /** Tag holds the value of the tag edge. */
  tag: EntTag[];
}

export interface EntEntityField {
  /** BooleanValue holds the value of the "boolean_value" field. */
  boolean_value: boolean;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the EntityFieldQuery when eager-loading is set.
   */
  edges: EntEntityFieldEdges;
  /** ID of the ent. */
  id: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** NumberValue holds the value of the "number_value" field. */
  number_value: number;
  /** TextValue holds the value of the "text_value" field. */
  text_value: string;
  /** TimeValue holds the value of the "time_value" field. */
  time_value: string;
  /** Type holds the value of the "type" field. */
  type: EntityfieldType;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntEntityFieldEdges {
  /** Entity holds the value of the entity edge. */
  entity: EntEntity;
}

export interface EntEntityHistoryEvent {
  /** ActorKind holds the value of the "actor_kind" field. */
  actor_kind: EntityhistoryeventActorKind;
  /** ActorName holds the value of the "actor_name" field. */
  actor_name: string;
  /** ActorUserID holds the value of the "actor_user_id" field. */
  actor_user_id: string;
  /** AppKeyID holds the value of the "app_key_id" field. */
  app_key_id: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the EntityHistoryEventQuery when eager-loading is set.
   */
  edges: EntEntityHistoryEventEdges;
  /** EntityID holds the value of the "entity_id" field. */
  entity_id: string;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** Kind holds the value of the "kind" field. */
  kind: EntityhistoryeventKind;
  /** OccurredAt holds the value of the "occurred_at" field. */
  occurred_at: string;
  /** Payload holds the value of the "payload" field. */
  payload: Record<string, any>;
  /** RevisionID holds the value of the "revision_id" field. */
  revision_id: string;
  /** Source holds the value of the "source" field. */
  source: EntityhistoryeventSource;
}

export interface EntEntityHistoryEventEdges {
  /** Entity holds the value of the entity edge. */
  entity: EntEntity;
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntEntityTemplate {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Default description for items created from this template */
  default_description: string;
  /** DefaultInsured holds the value of the "default_insured" field. */
  default_insured: boolean;
  /** DefaultLifetimeWarranty holds the value of the "default_lifetime_warranty" field. */
  default_lifetime_warranty: boolean;
  /** DefaultManufacturer holds the value of the "default_manufacturer" field. */
  default_manufacturer: string;
  /** Default model number for items created from this template */
  default_model_number: string;
  /** Default name template for items (can use placeholders) */
  default_name: string;
  /** DefaultQuantity holds the value of the "default_quantity" field. */
  default_quantity: number;
  /** Default tag IDs for items created from this template */
  default_tag_ids: string[];
  /** DefaultWarrantyDetails holds the value of the "default_warranty_details" field. */
  default_warranty_details: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the EntityTemplateQuery when eager-loading is set.
   */
  edges: EntEntityTemplateEdges;
  /** ID of the ent. */
  id: string;
  /** Whether to include purchase fields in items created from this template */
  include_purchase_fields: boolean;
  /** Whether to include sold fields in items created from this template */
  include_sold_fields: boolean;
  /** Whether to include warranty fields in items created from this template */
  include_warranty_fields: boolean;
  /** Name holds the value of the "name" field. */
  name: string;
  /** Notes holds the value of the "notes" field. */
  notes: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntEntityTemplateEdges {
  /** Fields holds the value of the fields edge. */
  fields: EntTemplateField[];
  /** Group holds the value of the group edge. */
  group: EntGroup;
  /** Location holds the value of the location edge. */
  location: EntEntity;
}

export interface EntEntityType {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the EntityTypeQuery when eager-loading is set.
   */
  edges: EntEntityTypeEdges;
  /** Icon holds the value of the "icon" field. */
  icon: string;
  /** ID of the ent. */
  id: string;
  /** IsLocation holds the value of the "is_location" field. */
  is_location: boolean;
  /** Name holds the value of the "name" field. */
  name: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntEntityTypeEdges {
  /** DefaultTemplate holds the value of the default_template edge. */
  default_template: EntEntityTemplate;
  /** Entities holds the value of the entities edge. */
  entities: EntEntity[];
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntExport {
  /** AppKeyID holds the value of the "app_key_id" field. */
  app_key_id: string;
  /** ArtifactPath holds the value of the "artifact_path" field. */
  artifact_path: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the ExportQuery when eager-loading is set.
   */
  edges: EntExportEdges;
  /** Error holds the value of the "error" field. */
  error: string;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** Kind holds the value of the "kind" field. */
  kind: ExportKind;
  /** Origin holds the value of the "origin" field. */
  origin: ExportOrigin;
  /** PreserveIds holds the value of the "preserve_ids" field. */
  preserve_ids: boolean;
  /** Progress holds the value of the "progress" field. */
  progress: number;
  /** SessionID holds the value of the "session_id" field. */
  session_id: string;
  /** SizeBytes holds the value of the "size_bytes" field. */
  size_bytes: number;
  /** Status holds the value of the "status" field. */
  status: ExportStatus;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntExportEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntGroup {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Currency holds the value of the "currency" field. */
  currency: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the GroupQuery when eager-loading is set.
   */
  edges: EntGroupEdges;
  /** ID of the ent. */
  id: string;
  /** LabelShowDescription holds the value of the "label_show_description" field. */
  label_show_description: boolean;
  /** LabelShowLocation holds the value of the "label_show_location" field. */
  label_show_location: boolean;
  /** LabelShowTags holds the value of the "label_show_tags" field. */
  label_show_tags: boolean;
  /** Origin URLs of earlier label QR/AR links */
  legacy_label_origins: string[];
  /** Name holds the value of the "name" field. */
  name: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntGroupEdges {
  /** AppKeyCollections holds the value of the app_key_collections edge. */
  app_key_collections: EntAppKeyCollection[];
  /** Entities holds the value of the entities edge. */
  entities: EntEntity[];
  /** EntityHistoryEvents holds the value of the entity_history_events edge. */
  entity_history_events: EntEntityHistoryEvent[];
  /** EntityTemplates holds the value of the entity_templates edge. */
  entity_templates: EntEntityTemplate[];
  /** EntityTypes holds the value of the entity_types edge. */
  entity_types: EntEntityType[];
  /** Exports holds the value of the exports edge. */
  exports: EntExport[];
  /** InvitationTokens holds the value of the invitation_tokens edge. */
  invitation_tokens: EntGroupInvitationToken[];
  /** MaintenanceReminders holds the value of the maintenance_reminders edge. */
  maintenance_reminders: EntHostedMaintenanceReminder[];
  /** McpBatchCommands holds the value of the mcp_batch_commands edge. */
  mcp_batch_commands: EntMCPBatchCommand[];
  /** Notifiers holds the value of the notifiers edge. */
  notifiers: EntNotifier[];
  /** OfflineCommandReceipts holds the value of the offline_command_receipts edge. */
  offline_command_receipts: EntOfflineCommandReceipt[];
  /** Tags holds the value of the tags edge. */
  tags: EntTag[];
  /** UserGroups holds the value of the user_groups edge. */
  user_groups: EntUserGroup[];
  /** Users holds the value of the users edge. */
  users: EntUser[];
}

export interface EntGroupInvitationToken {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the GroupInvitationTokenQuery when eager-loading is set.
   */
  edges: EntGroupInvitationTokenEdges;
  /** ExpiresAt holds the value of the "expires_at" field. */
  expires_at: string;
  /** ID of the ent. */
  id: string;
  /** Purpose holds the value of the "purpose" field. */
  purpose: string;
  /** RecipientEmail holds the value of the "recipient_email" field. */
  recipientEmail: string;
  /** RecipientIssuer holds the value of the "recipient_issuer" field. */
  recipientIssuer: string;
  /** RecipientSubject holds the value of the "recipient_subject" field. */
  recipientSubject: string;
  /** RevokedAt holds the value of the "revoked_at" field. */
  revokedAt: string;
  /** Role holds the value of the "role" field. */
  role: string;
  /** Token holds the value of the "token" field. */
  token: number[];
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** Uses holds the value of the "uses" field. */
  uses: number;
}

export interface EntGroupInvitationTokenEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntHostedMaintenanceReminder {
  /** Attempts holds the value of the "attempts" field. */
  attempts: number;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the HostedMaintenanceReminderQuery when eager-loading is set.
   */
  edges: EntHostedMaintenanceReminderEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** LastCode holds the value of the "last_code" field. */
  last_code: string;
  /** LocalDate holds the value of the "local_date" field. */
  local_date: Date | string;
  /** Status holds the value of the "status" field. */
  status: HostedmaintenancereminderStatus;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntHostedMaintenanceReminderEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntHostedSession {
  /** AccessExpiresAt holds the value of the "access_expires_at" field. */
  access_expires_at: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the HostedSessionQuery when eager-loading is set.
   */
  edges: EntHostedSessionEdges;
  /** ID of the ent. */
  id: string;
  /** Issuer holds the value of the "issuer" field. */
  issuer: string;
  /** LeaseCheckedAt holds the value of the "lease_checked_at" field. */
  lease_checked_at: string;
  /** LeaseUntil holds the value of the "lease_until" field. */
  lease_until: string;
  /** RevokedAt holds the value of the "revoked_at" field. */
  revoked_at: string;
  /** RevokedReason holds the value of the "revoked_reason" field. */
  revoked_reason: string;
  /** Sid holds the value of the "sid" field. */
  sid: string;
  /** Subject holds the value of the "subject" field. */
  subject: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntHostedSessionEdges {
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntMCPBatchCommand {
  /** AppKeyID holds the value of the "app_key_id" field. */
  app_key_id: string;
  /** Changed holds the value of the "changed" field. */
  changed: number;
  /** CommandID holds the value of the "command_id" field. */
  command_id: string;
  /** ConfirmationRequired holds the value of the "confirmation_required" field. */
  confirmation_required: boolean;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the MCPBatchCommandQuery when eager-loading is set.
   */
  edges: EntMCPBatchCommandEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** Matched holds the value of the "matched" field. */
  matched: number;
  /** RequestHash holds the value of the "request_hash" field. */
  request_hash: string;
  /** SelectionIds holds the value of the "selection_ids" field. */
  selection_ids: string[];
  /** Status holds the value of the "status" field. */
  status: McpbatchcommandStatus;
  /** Unchanged holds the value of the "unchanged" field. */
  unchanged: number;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntMCPBatchCommandEdges {
  /** AppKey holds the value of the app_key edge. */
  app_key: EntAppKey;
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntMaintenanceEntry {
  /** Cost holds the value of the "cost" field. */
  cost: number;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Date holds the value of the "date" field. */
  date: Date | string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the MaintenanceEntryQuery when eager-loading is set.
   */
  edges: EntMaintenanceEntryEdges;
  /** EntityID holds the value of the "entity_id" field. */
  entity_id: string;
  /** ID of the ent. */
  id: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** ScheduledDate holds the value of the "scheduled_date" field. */
  scheduled_date: Date | string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntMaintenanceEntryEdges {
  /** Entity holds the value of the entity edge. */
  entity: EntEntity;
}

export interface EntNotifier {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the NotifierQuery when eager-loading is set.
   */
  edges: EntNotifierEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** IsActive holds the value of the "is_active" field. */
  is_active: boolean;
  /** Name holds the value of the "name" field. */
  name: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntNotifierEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntOfflineCommandReceipt {
  /** AcceptedAt holds the value of the "accepted_at" field. */
  accepted_at: string;
  /** CommandID holds the value of the "command_id" field. */
  command_id: string;
  /** CommandType holds the value of the "command_type" field. */
  command_type: string;
  /** ContentHash holds the value of the "content_hash" field. */
  content_hash: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the OfflineCommandReceiptQuery when eager-loading is set.
   */
  edges: EntOfflineCommandReceiptEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** ID of the ent. */
  id: string;
  /** InstanceEpoch holds the value of the "instance_epoch" field. */
  instance_epoch: string;
  /** MembershipID holds the value of the "membership_id" field. */
  membership_id: string;
  /** PrincipalID holds the value of the "principal_id" field. */
  principal_id: string;
  /** ReplayWindowEndsAt holds the value of the "replay_window_ends_at" field. */
  replay_window_ends_at: string;
  /** ResultBody holds the value of the "result_body" field. */
  result_body: string;
  /** StateRevision holds the value of the "state_revision" field. */
  state_revision: number;
  /** Status holds the value of the "status" field. */
  status: OfflinecommandreceiptStatus;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntOfflineCommandReceiptEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
}

export interface EntPasswordResetTokens {
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the PasswordResetTokensQuery when eager-loading is set.
   */
  edges: EntPasswordResetTokensEdges;
  /** ExpiresAt holds the value of the "expires_at" field. */
  expires_at: string;
  /** ID of the ent. */
  id: string;
  /** Token holds the value of the "token" field. */
  token: number[];
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
  /** UsedAt holds the value of the "used_at" field. */
  used_at: string;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntPasswordResetTokensEdges {
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface EntTag {
  /** Color holds the value of the "color" field. */
  color: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the TagQuery when eager-loading is set.
   */
  edges: EntTagEdges;
  /** Icon holds the value of the "icon" field. */
  icon: string;
  /** ID of the ent. */
  id: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntTagEdges {
  /** Children holds the value of the children edge. */
  children: EntTag[];
  /** Entities holds the value of the entities edge. */
  entities: EntEntity[];
  /** Group holds the value of the group edge. */
  group: EntGroup;
  /** Parent holds the value of the parent edge. */
  parent: EntTag;
}

export interface EntTemplateField {
  /** BooleanValue holds the value of the "boolean_value" field. */
  boolean_value: boolean;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** Description holds the value of the "description" field. */
  description: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the TemplateFieldQuery when eager-loading is set.
   */
  edges: EntTemplateFieldEdges;
  /** ID of the ent. */
  id: string;
  /** Name holds the value of the "name" field. */
  name: string;
  /** NumberValue holds the value of the "number_value" field. */
  number_value: number;
  /** TextValue holds the value of the "text_value" field. */
  text_value: string;
  /** TimeValue holds the value of the "time_value" field. */
  time_value: string;
  /** Type holds the value of the "type" field. */
  type: TemplatefieldType;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntTemplateFieldEdges {
  /** EntityTemplate holds the value of the entity_template edge. */
  entity_template: EntEntityTemplate;
}

export interface EntUser {
  /** ActivatedOn holds the value of the "activated_on" field. */
  activated_on: string;
  /** CreatedAt holds the value of the "created_at" field. */
  created_at: string;
  /** DefaultGroupID holds the value of the "default_group_id" field. */
  default_group_id: string;
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the UserQuery when eager-loading is set.
   */
  edges: EntUserEdges;
  /** Email holds the value of the "email" field. */
  email: string;
  /** ID of the ent. */
  id: string;
  /** IsSuperuser holds the value of the "is_superuser" field. */
  is_superuser: boolean;
  /** Name holds the value of the "name" field. */
  name: string;
  /** OidcIssuer holds the value of the "oidc_issuer" field. */
  oidc_issuer: string;
  /** OidcSubject holds the value of the "oidc_subject" field. */
  oidc_subject: string;
  /** Settings holds the value of the "settings" field. */
  settings: Record<string, any>;
  /** Superuser holds the value of the "superuser" field. */
  superuser: boolean;
  /** UpdatedAt holds the value of the "updated_at" field. */
  updated_at: string;
}

export interface EntUserEdges {
  /** APIKeys holds the value of the api_keys edge. */
  api_keys: EntAPIKey[];
  /** AppKeys holds the value of the app_keys edge. */
  app_keys: EntAppKey[];
  /** AuthTokens holds the value of the auth_tokens edge. */
  auth_tokens: EntAuthTokens[];
  /** Groups holds the value of the groups edge. */
  groups: EntGroup[];
  /** HostedSessions holds the value of the hosted_sessions edge. */
  hosted_sessions: EntHostedSession[];
  /** Notifiers holds the value of the notifiers edge. */
  notifiers: EntNotifier[];
  /** PasswordResetTokens holds the value of the password_reset_tokens edge. */
  password_reset_tokens: EntPasswordResetTokens[];
  /** UserGroups holds the value of the user_groups edge. */
  user_groups: EntUserGroup[];
}

export interface EntUserGroup {
  /**
   * Edges holds the relations/edges for other nodes in the graph.
   * The values are being populated by the UserGroupQuery when eager-loading is set.
   */
  edges: EntUserGroupEdges;
  /** GroupID holds the value of the "group_id" field. */
  group_id: string;
  /** Role holds the value of the "role" field. */
  role: UsergroupRole;
  /** UserID holds the value of the "user_id" field. */
  user_id: string;
}

export interface EntUserGroupEdges {
  /** Group holds the value of the group edge. */
  group: EntGroup;
  /** User holds the value of the user edge. */
  user: EntUser;
}

export interface APIKeyCreate {
  expiresAt?: string | null;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
}

export interface APIKeyCreatedOut {
  createdAt: Date | string;
  expiresAt?: string | null;
  id: string;
  lastUsedAt?: string | null;
  name: string;
  token: string;
  userId: string;
}

export interface APIKeyOut {
  createdAt: Date | string;
  expiresAt?: string | null;
  id: string;
  lastUsedAt?: string | null;
  name: string;
  userId: string;
}

export interface AppKeyCollectionOut {
  access: "read" | "write";
  collectionId: string;
}

export interface AppKeyCreatedOut {
  collections: AppKeyCollectionOut[];
  createdAt: Date | string;
  expiresAt?: string | null;
  id: string;
  lastUsedAt?: string | null;
  name: string;
  token: string;
  userId: string;
}

export interface AppKeyOut {
  collections: AppKeyCollectionOut[];
  createdAt: Date | string;
  expiresAt?: string | null;
  id: string;
  lastUsedAt?: string | null;
  name: string;
  userId: string;
}

export interface BarcodeProduct {
  barcode: string;
  imageBase64: string;
  imageURL: string;
  item: EntityCreate;
  manufacturer: string;
  /** Identifications */
  modelNumber: string;
  /** Extras */
  notes: string;
  search_engine_name: string;
}

export interface CommercialUsageCounter {
  limit?: number | null;
  used: number;
}

export interface CommercialUsageSummary {
  attachmentBytes: CommercialUsageCounter;
  collectionPlaces: CommercialUsageCounter;
  guests: CommercialUsageCounter;
  items: CommercialUsageCounter;
  limitsActive: boolean;
}

export interface DuplicateOptions {
  copyAttachments: boolean;
  copyCustomFields: boolean;
  copyMaintenance: boolean;
  copyPrefix: string;
}

export interface EntityCreate {
  /** @maxLength 1000 */
  description: string;
  entityTypeId: string;
  /** Only needed when ParentID is another item and this lives elsewhere (#1688). */
  locationId?: string | null;
  /** @maxLength 255 */
  manufacturer?: string | null;
  /**
   * Identifications — optional at create time; populated e.g. by the
   * barcode product-search import flow (#1578).
   * @maxLength 255
   */
  modelNumber?: string | null;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  parentId?: string | null;
  quantity: number;
  /** Edges */
  tagIds: string[];
}

export interface EntityFieldData {
  booleanValue: boolean;
  id: string;
  name: string;
  numberValue: number;
  textValue: string;
  timeValue?: string | null;
  type: string;
}

export interface EntityFieldPatchOps {
  remove: EntityFieldRemove[];
  set: EntityFieldSet[];
}

export interface EntityFieldRemove {
  id?: string | null;
  name?: string | null;
}

export interface EntityFieldSet {
  booleanValue?: boolean | null;
  id?: string | null;
  name?: string | null;
  numberValue?: number | null;
  textValue?: string | null;
  timeValue?: string | null;
  type: string;
}

export interface EntityHistoryActor {
  id?: string | null;
  kind: HistoryActorKind;
  name: string;
}

export interface EntityHistoryEvent {
  actor: EntityHistoryActor;
  id: string;
  kind: HistoryKind;
  occurredAt: string;
  payload: Record<string, any>;
  revisionId: string;
  source: HistorySource;
}

export interface EntityHistoryPage {
  items: EntityHistoryEvent[];
  nextCursor?: string | null;
}

export interface EntityListResult {
  items: EntitySummary[];
  page: number;
  pageSize: number;
  total: number;
  totalPrice: number;
}

export interface EntityOut {
  archived: boolean;
  /** @example "0" */
  assetId: string;
  attachments: ItemAttachment[];
  /** Container-specific fields (for entities whose entity_type.is_location = true) */
  children: EntitySummary[];
  createdAt: Date | string;
  description: string;
  entityType?: EntityTypeSummary | null;
  fields: EntityFieldData[];
  id: string;
  imageId?: string | null;
  insured: boolean;
  /** Container-specific (populated when querying locations) */
  itemCount: number;
  /** Warranty */
  lifetimeWarranty: boolean;
  /**
   * Location is resolved: this entity's own location, else the nearest
   * location ancestor. Read-only — write via LocationID.
   */
  location?: EntitySummary | null;
  /**
   * LocationID is set only when this entity has its own location, nil when
   * inherited. Same name as the EntityUpdate field so a GET/PUT round trip
   * doesn't pin an inherited location or drop an explicit one.
   */
  locationId?: string | null;
  manufacturer: string;
  modelNumber: string;
  name: string;
  /** Extras */
  notes: string;
  /** Edges */
  parent?: EntitySummary | null;
  /** Purchase */
  purchaseDate: Date | string;
  purchaseFrom: string;
  purchasePrice: number;
  quantity: number;
  serialNumber: string;
  /** Sold */
  soldDate: Date | string;
  soldNotes: string;
  soldPrice: number;
  soldTo: string;
  syncChildEntityLocations: boolean;
  tags: TagSummary[];
  thumbnailId?: string | null;
  totalPrice: number;
  updatedAt: Date | string;
  warrantyDetails: string;
  warrantyExpires: Date | string;
}

export interface EntityPatch {
  archived?: boolean | null;
  assetId?: string | null;
  clearLocation?: boolean | null;
  clearParent?: boolean | null;
  /** @maxLength 1000 */
  description?: string | null;
  entityTypeId?: string | null;
  fields?: EntityFieldPatchOps | null;
  id: string;
  insured?: boolean | null;
  lifetimeWarranty?: boolean | null;
  locationId?: string | null;
  /** @maxLength 255 */
  manufacturer?: string | null;
  /** @maxLength 255 */
  modelNumber?: string | null;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name?: string | null;
  /** @maxLength 1000 */
  notes?: string | null;
  parentId?: string | null;
  purchaseDate?: string | null;
  /** @maxLength 255 */
  purchaseFrom?: string | null;
  purchasePrice?: number | null;
  quantity?: number | null;
  /** @maxLength 255 */
  serialNumber?: string | null;
  soldDate?: string | null;
  /** @maxLength 1000 */
  soldNotes?: string | null;
  soldPrice?: number | null;
  /** @maxLength 255 */
  soldTo?: string | null;
  tagIds?: string[] | null;
  /** @maxLength 1000 */
  warrantyDetails?: string | null;
  warrantyExpires?: string | null;
}

export interface EntityPath {
  id: string;
  name: string;
  type: EntityPathType;
}

export interface EntitySummary {
  archived: boolean;
  /** @example "0" */
  assetId: string;
  createdAt: Date | string;
  description: string;
  entityType?: EntityTypeSummary | null;
  id: string;
  imageId?: string | null;
  insured: boolean;
  /** Container-specific (populated when querying locations) */
  itemCount: number;
  /**
   * Location is resolved: this entity's own location, else the nearest
   * location ancestor. Read-only — write via LocationID.
   */
  location?: EntitySummary | null;
  name: string;
  /** Edges */
  parent?: EntitySummary | null;
  purchasePrice: number;
  quantity: number;
  /** Sale details */
  soldDate: Date | string;
  tags: TagSummary[];
  thumbnailId?: string | null;
  updatedAt: Date | string;
}

export interface EntityTemplateCreate {
  /** @maxLength 1000 */
  defaultDescription?: string | null;
  defaultInsured: boolean;
  defaultLifetimeWarranty: boolean;
  /** Default location and tags */
  defaultLocationId?: string | null;
  /** @maxLength 255 */
  defaultManufacturer?: string | null;
  /** @maxLength 255 */
  defaultModelNumber?: string | null;
  /** @maxLength 255 */
  defaultName?: string | null;
  /** Default values for entities */
  defaultQuantity?: number | null;
  defaultTagIds?: string[] | null;
  /** @maxLength 1000 */
  defaultWarrantyDetails?: string | null;
  /** @maxLength 1000 */
  description: string;
  /** Custom fields */
  fields: TemplateField[];
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  /** Metadata flags */
  includeWarrantyFields: boolean;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  /** @maxLength 1000 */
  notes: string;
}

export interface EntityTemplateOut {
  createdAt: Date | string;
  defaultDescription: string;
  defaultInsured: boolean;
  defaultLifetimeWarranty: boolean;
  /** Default location and tags */
  defaultLocation: TemplateLocationSummary;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultName: string;
  /** Default values for entities */
  defaultQuantity: number;
  defaultTags: TemplateTagSummary[];
  defaultWarrantyDetails: string;
  description: string;
  /** Custom fields */
  fields: TemplateField[];
  id: string;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  /** Metadata flags */
  includeWarrantyFields: boolean;
  name: string;
  notes: string;
  updatedAt: Date | string;
}

export interface EntityTemplateSummary {
  createdAt: Date | string;
  description: string;
  id: string;
  name: string;
  updatedAt: Date | string;
}

export interface EntityTemplateUpdate {
  /** @maxLength 1000 */
  defaultDescription?: string | null;
  defaultInsured: boolean;
  defaultLifetimeWarranty: boolean;
  /** Default location and tags */
  defaultLocationId?: string | null;
  /** @maxLength 255 */
  defaultManufacturer?: string | null;
  /** @maxLength 255 */
  defaultModelNumber?: string | null;
  /** @maxLength 255 */
  defaultName?: string | null;
  /** Default values for entities */
  defaultQuantity?: number | null;
  defaultTagIds?: string[] | null;
  /** @maxLength 1000 */
  defaultWarrantyDetails?: string | null;
  /** @maxLength 1000 */
  description: string;
  /** Custom fields */
  fields: TemplateField[];
  id: string;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  /** Metadata flags */
  includeWarrantyFields: boolean;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  /** @maxLength 1000 */
  notes: string;
}

export interface EntityTypeCreate {
  defaultTemplateId: string;
  icon: string;
  isLocation: boolean;
  name: string;
}

export interface EntityTypeSummary {
  createdAt: Date | string;
  defaultTemplate: EntityTemplateSummary;
  defaultTemplateId: string;
  description: string;
  icon: string;
  id: string;
  isLocation: boolean;
  name: string;
  updatedAt: Date | string;
}

export interface EntityTypeUpdate {
  defaultTemplateId: string;
  icon: string;
  id: string;
  isLocation: boolean;
  name: string;
}

export interface EntityUpdate {
  archived: boolean;
  assetId: string;
  /** @maxLength 1000 */
  description: string;
  entityTypeId: string;
  fields: EntityFieldData[];
  id: string;
  insured: boolean;
  /** Warranty */
  lifetimeWarranty: boolean;
  /**
   * Only needed when ParentID is another item and this lives elsewhere (#1688).
   * Otherwise ParentID carries the location. See resolveLocationOverride.
   */
  locationId?: string | null;
  /** @maxLength 255 */
  manufacturer: string;
  modelNumber: string;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  /**
   * Extras
   * @maxLength 1000
   */
  notes: string;
  parentId?: string | null;
  /** Purchase */
  purchaseDate: Date | string;
  /** @maxLength 255 */
  purchaseFrom: string;
  purchasePrice?: number | null;
  quantity: number;
  /** Identifications */
  serialNumber: string;
  /** Sold */
  soldDate: Date | string;
  soldNotes: string;
  soldPrice?: number | null;
  /** @maxLength 255 */
  soldTo: string;
  syncChildEntityLocations: boolean;
  /** Edges */
  tagIds: string[];
  warrantyDetails: string;
  warrantyExpires: Date | string;
}

export interface ExportOut {
  appKeyId: string;
  artifactPath: string;
  createdAt: Date | string;
  error: string;
  groupId: string;
  id: string;
  /**
   * Kind is "export" for server-produced backup artifacts, "import" for
   * user-uploaded restore zips. The lifecycle fields below behave the
   * same for both.
   */
  kind: string;
  /**
   * PreserveIDs records whether an import job was admitted with the opt-in
   * preserveIds query flag. Exports always report false.
   */
  preserveIds: boolean;
  progress: number;
  sessionId: string;
  sizeBytes: number;
  status: string;
  updatedAt: Date | string;
}

export interface Group {
  closure?: GroupClosure;
  commercialStatus?: "unconfirmed" | "active" | "inactive";
  createdAt: Date | string;
  currency: string;
  id: string;
  labelSettings: LabelSettings;
  legacyLabelOrigins: string[];
  name: string;
  /**
   * Role is the acting user's role in this collection. It is set by list
   * queries that know the user and omitted elsewhere.
   */
  role: string;
  updatedAt: Date | string;
}

export interface GroupClosure {
  cancelledAt?: Date | string;
  deadlineAt?: Date | string;
  notifiedAt?: Date | string;
  requestedAt?: Date | string;
  revision: number;
  state: "open" | "expired" | "cancelled";
}

export interface GroupInvitation {
  expiresAt: Date | string;
  group: Group;
  id: string;
  purpose: string;
  recipientEmail: string;
  recipientIssuer: string;
  recipientSubject: string;
  revokedAt: string;
  role: string;
  uses: number;
}

export interface GroupNotificationSettings {
  maintenanceRemindersEnabled: boolean;
}

export interface GroupStatistics {
  totalItemPrice: number;
  totalItems: number;
  totalLocations: number;
  totalTags: number;
  totalUsers: number;
  totalWithWarranty: number;
}

export interface GroupUpdate {
  currency: string;
  labelSettings?: LabelSettingsUpdate | null;
  legacyLabelOrigins: string[];
  name: string;
}

export interface ItemAttachment {
  createdAt: Date | string;
  id: string;
  mimeType: string;
  path: string;
  primary: boolean;
  thumbnail: EntAttachment;
  title: string;
  type: string;
  updatedAt: Date | string;
}

export interface ItemAttachmentUpdate {
  primary: boolean;
  title: string;
  type: string;
}

export interface LabelSettings {
  showDescription: boolean;
  showLocation: boolean;
  showTags: boolean;
}

export interface LabelSettingsUpdate {
  showDescription?: boolean | null;
  showLocation?: boolean | null;
  showTags?: boolean | null;
}

export interface MaintenanceEntry {
  completedDate: Date | string;
  /** @example "0" */
  cost: string;
  description: string;
  id: string;
  name: string;
  scheduledDate: Date | string;
}

export interface MaintenanceEntryCreate {
  completedDate: Date | string;
  /** @example "0" */
  cost: string;
  description: string;
  name: string;
  scheduledDate: Date | string;
}

export interface MaintenanceEntryUpdate {
  completedDate: Date | string;
  /** @example "0" */
  cost: string;
  description: string;
  name: string;
  scheduledDate: Date | string;
}

export interface MaintenanceEntryWithDetails {
  completedDate: Date | string;
  /** @example "0" */
  cost: string;
  description: string;
  id: string;
  itemID: string;
  itemName: string;
  name: string;
  scheduledDate: Date | string;
}

export interface NotifierCreate {
  isActive: boolean;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  url: string;
}

export interface NotifierOut {
  createdAt: Date | string;
  groupId: string;
  id: string;
  isActive: boolean;
  name: string;
  updatedAt: Date | string;
  url: string;
  userId: string;
}

export interface NotifierUpdate {
  isActive: boolean;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  url?: string | null;
}

export interface OfflineCollectionSnapshot {
  capturedAt: string;
  collection: OfflineSnapshotCollection;
  collectionId: string;
  contractVersion: number;
  entities: OfflineSnapshotEntity[];
  entityTypes: OfflineSnapshotEntityType[];
  history: OfflineHistoryEvent[];
  historyWindow: OfflineHistoryWindow;
  maintenanceEntries: OfflineSnapshotMaintenanceEntry[];
  snapshotVersion: string;
  tags: OfflineSnapshotTag[];
  templates: OfflineSnapshotTemplate[];
  write: OfflineSnapshotWrite;
}

export interface OfflineCommandConflict {
  current: any;
  currentVersion: string;
  expected: any;
  field: string;
  recordId: string;
  recordType: string;
}

export interface OfflineCommandEnvelope {
  batchId: string;
  collectionId: string;
  commandId: string;
  contractVersion: number;
  instanceEpoch: string;
  membershipId: string;
  payload: object;
  preconditions: object;
  type: string;
}

export interface OfflineCommandRemovedRecords {
  attachments: string[];
  entities: string[];
  entityTypes: string[];
  maintenanceEntries: string[];
  tags: string[];
  templates: string[];
}

export interface OfflineCommandResult {
  acceptedAt: string;
  batchId: string;
  code: string;
  commandId: string;
  conflicts: OfflineCommandConflict[];
  contractVersion: number;
  current: OfflineCommandResultRecords;
  instanceEpoch: string;
  membershipId: string;
  reason: string;
  records: OfflineCommandResultRecords;
  removed: OfflineCommandRemovedRecords;
  replayWindowEndsAt: string;
  stateRevision: number;
  status: string;
}

export interface OfflineCommandResultRecords {
  entities: OfflineSnapshotEntity[];
  entityTypes: OfflineSnapshotEntityType[];
  maintenanceEntries: OfflineSnapshotMaintenanceEntry[];
  tags: OfflineSnapshotTag[];
  templates: OfflineSnapshotTemplate[];
}

export interface OfflineHistoryEvent {
  actor: EntityHistoryActor;
  entityId: string;
  id: string;
  kind: HistoryKind;
  occurredAt: string;
  payload: Record<string, any>;
  revisionId: string;
  source: HistorySource;
}

export interface OfflineHistoryWindow {
  maxPerEntity: number;
  maxTotal: number;
  months: number;
  truncated: boolean;
}

export interface OfflineSnapshotAttachment {
  externalLink: boolean;
  id: string;
  kind: string;
  mimeType: string;
  parentAttachmentId?: string | null;
  primary: boolean;
  sizeBytes: number;
  thumbnailId?: string | null;
  title: string;
  type: string;
  url?: string | null;
  version: string;
}

export interface OfflineSnapshotCollection {
  currency: string;
  id: string;
  labelSettings: LabelSettings;
  legacyLabelOrigins: string[];
  name: string;
}

export interface OfflineSnapshotEntity {
  archived: boolean;
  assetId: string;
  attachments: OfflineSnapshotAttachment[];
  createdAt: Date | string;
  description: string;
  entityTypeId?: string | null;
  fields: OfflineSnapshotField[];
  id: string;
  insured: boolean;
  lifetimeWarranty: boolean;
  locationId?: string | null;
  manufacturer: string;
  modelNumber: string;
  name: string;
  notes: string;
  parentId?: string | null;
  purchaseDate?: string | null;
  purchaseFrom: string;
  purchasePrice: number;
  quantity: number;
  serialNumber: string;
  soldDate?: string | null;
  soldNotes: string;
  soldPrice: number;
  soldTo: string;
  syncChildEntityLocations: boolean;
  tagIds: string[];
  updatedAt: Date | string;
  version: string;
  warrantyDetails: string;
  warrantyExpires?: string | null;
}

export interface OfflineSnapshotEntityType {
  defaultTemplateId?: string | null;
  description: string;
  icon: string;
  id: string;
  isLocation: boolean;
  name: string;
  version: string;
}

export interface OfflineSnapshotField {
  booleanValue: boolean;
  id: string;
  name: string;
  numberValue: number;
  textValue: string;
  timeValue?: string | null;
  type: string;
}

export interface OfflineSnapshotMaintenanceEntry {
  completedDate?: string | null;
  cost: string;
  description: string;
  entityId: string;
  id: string;
  name: string;
  scheduledDate?: string | null;
  version: string;
}

export interface OfflineSnapshotTag {
  color: string;
  description: string;
  icon: string;
  id: string;
  name: string;
  parentId: string;
  version: string;
}

export interface OfflineSnapshotTemplate {
  defaultDescription: string;
  defaultInsured: boolean;
  defaultLifetimeWarranty: boolean;
  defaultLocationId?: string | null;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultName: string;
  defaultQuantity: number;
  defaultTagIds: string[];
  defaultWarrantyDetails: string;
  description: string;
  fields: OfflineSnapshotField[];
  id: string;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  includeWarrantyFields: boolean;
  name: string;
  notes: string;
  version: string;
}

export interface OfflineSnapshotWrite {
  contractVersion: number;
  instanceEpoch: string;
  membershipId: string;
  stateRevision: number;
}

export interface PaginationResultEntitySummary {
  items: EntitySummary[];
  page: number;
  pageSize: number;
  total: number;
}

export interface TagCreate {
  color: string;
  /** @maxLength 1000 */
  description: string;
  /** @maxLength 255 */
  icon: string;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  parentId?: string | null;
}

export interface TagOut {
  children: TagSummary[];
  color: string;
  createdAt: Date | string;
  description: string;
  icon: string;
  id: string;
  name: string;
  parent?: TagSummary | null;
  parentId?: string | null;
  updatedAt: Date | string;
}

export interface TagSummary {
  color: string;
  createdAt: Date | string;
  description: string;
  icon: string;
  id: string;
  name: string;
  parentId?: string | null;
  updatedAt: Date | string;
}

export interface TagUpdate {
  color: string;
  /** @maxLength 1000 */
  description: string;
  /** @maxLength 255 */
  icon: string;
  id: string;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  parentId?: string | null;
}

export interface TemplateField {
  booleanValue: boolean;
  id: string;
  name: string;
  numberValue: number;
  textValue: string;
  timeValue: string;
  type: string;
}

export interface TemplateLocationSummary {
  id: string;
  name: string;
}

export interface TemplateTagSummary {
  id: string;
  name: string;
}

export interface TotalsByOrganizer {
  id: string;
  name: string;
  total: number;
}

export interface TreeItem {
  children: TreeItem[];
  id: string;
  name: string;
  type: string;
}

export interface UserOut {
  defaultGroupId: string;
  email: string;
  groupIds: string[];
  id: string;
  isSuperuser: boolean;
  name: string;
  oidcIssuer: string;
  oidcSubject: string;
}

export interface UserSummary {
  email: string;
  id: string;
  name: string;
}

export interface UserUpdate {
  email: string;
  name: string;
}

export interface ValueOverTime {
  end: string;
  entries: ValueOverTimeEntry[];
  start: string;
  valueAtEnd: number;
  valueAtStart: number;
}

export interface ValueOverTimeEntry {
  date: Date | string;
  name: string;
  value: number;
}

export interface Latest {
  date: Date | string;
  version: string;
}

export interface SubscriptionLimits {
  attachmentBytes: number;
  collectionSlots: number;
  guests?: number | null;
  items: number;
}

export interface SubscriptionOut {
  currentPeriodEndsAt: string;
  plan: SubscriptionPlan;
  state: "active" | "paused" | "cancelled";
}

export interface SubscriptionPlan {
  description: string;
  limits: SubscriptionLimits;
  name: string;
  planId: string;
  planVersionId: string;
  priceKopecks: number;
  revision: number;
  trial: boolean;
}

export interface UserRegistration {
  email: string;
  name: string;
  password: string;
  token: string;
}

export interface APISummary {
  allowRegistration: boolean;
  build: Build;
  /**
   * Cabinet carries the hosted account screens so a signed-in user can open
   * personal settings instead of the core's local profile forms. It is
   * absent in self-hosted mode.
   */
  cabinet?: CabinetStatus;
  cloud?: boolean;
  correspondingSource?: CorrespondingSource;
  demo: boolean;
  /**
   * Docs carries the deployment's own help site so the client links to
   * the configured documentation instead of the upstream HomeBox site.
   * It is absent when no address is configured or in self-hosted mode.
   */
  docs?: DocsStatus;
  health: boolean;
  labelPrinting: boolean;
  latest: Latest;
  message: string;
  oidc: OIDCStatus;
  /**
   * PersonalDataConsent reports that the hosted repeat-consent gate is on,
   * so the release check can tell a core that applies it from an older
   * image. It is omitted in self-hosted mode and when the gate is off.
   */
  personalDataConsent: boolean;
  telemetry: TelemetryStatus;
  title: string;
  versions: string[];
}

export interface ActionAmountResult {
  completed: number;
}

export interface AppKeyCollectionPayload {
  access: "read" | "write";
  collectionId: string;
}

export interface AppKeyCreatePayload {
  collections: AppKeyCollectionPayload[];
  expiresAt?: string | null;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  noExpiration: boolean;
}

export interface Build {
  buildTime: string;
  commit: string;
  version: string;
}

export interface CabinetStatus {
  homeUrl: string;
  passwordUrl: string;
}

export interface ChangePassword {
  current: string;
  new: string;
}

export interface CorrespondingSource {
  commit: string;
  url: string;
  version: string;
}

export interface CreateRequest {
  name: string;
}

export interface DocsStatus {
  url: string;
}

export interface EntityTemplateCreateItemRequest {
  /** @maxLength 1000 */
  description: string;
  /**
   * EntityTypeID is the entity type selected by the user. When set it takes
   * precedence; when empty the repository falls back to the group's default.
   */
  entityTypeId: string;
  locationId?: string | null;
  /**
   * @minLength 1
   * @maxLength 255
   */
  name: string;
  parentId: string;
  quantity: number;
  tagIds: string[];
}

export interface ForgotPasswordRequest {
  /** @example "user@example.com" */
  email: string;
}

export interface GroupAcceptInvitationResponse {
  id: string;
  name: string;
}

export interface GroupClosureResponse {
  closure?: GroupClosure;
  collectionId: string;
}

export interface GroupDeletionConfirmation {
  collectionId: string;
  confirmedAt: string;
  status: string;
}

export interface GroupInvitation {
  expiresAt: Date | string;
  id: string;
  recipientEmail: string;
  recipientIssuer: string;
  recipientSubject: string;
  role: string;
  token: string;
  uses: number;
}

export interface GroupInvitationCreate {
  expiresAt: Date | string;
  recipientEmail: string;
  recipientIssuer: string;
  recipientSubject: string;
  role: string;
  /**
   * @min 1
   * @max 100
   */
  uses: number;
}

export interface LoginForm {
  /** @example "admin" */
  password: string;
  stayLoggedIn: boolean;
  /** @example "admin@admin.com" */
  username: string;
}

export interface LogoutResponse {
  endSessionUrl: string;
}

export interface OIDCStatus {
  allowLocal: boolean;
  autoRedirect: boolean;
  buttonText: string;
  enabled: boolean;
}

export interface OfflineBackupKitSelection {
  attachmentIds: string[];
}

export interface ResetPasswordRequest {
  /** @minLength 6 */
  password: string;
  /** @minLength 20 */
  token: string;
}

export interface ResultsRepoExportOut {
  items: ExportOut[];
}

export interface TelemetryStatus {
  enabled: boolean;
}

export interface TokenResponse {
  attachmentToken: string;
  expiresAt: Date | string;
  token: string;
}

export interface WipeInventoryOptions {
  wipeLocations: boolean;
  wipeMaintenance: boolean;
  wipeTags: boolean;
}

export interface Wrapped {
  item: any;
}

export interface ExternalAttachmentRequest {
  attachment_type: string;
  external_id: string;
  source_type: string;
  title: string;
}

export interface ValidateErrorResponse {
  code: string;
  error: string;
  fields: string;
}
