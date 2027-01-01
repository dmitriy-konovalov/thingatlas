/**
 * Client-side contract for the offline collection copy.
 *
 * The field list mirrors docs/offline-pwa-v1.md. The validator only copies
 * documented fields into these structures, so unexpected server properties
 * (including any credential or session token) never reach IndexedDB.
 */

import type { OfflineQueueCounts } from "./write-queue";

export const OFFLINE_CONTRACT_VERSION = 1 as const;
export const OFFLINE_SCHEMA_VERSION = 1 as const;

export interface OfflineSnapshotHistoryWindow {
  months: number;
  maxPerEntity: number;
  maxTotal: number;
  truncated: boolean;
}

export const DEFAULT_OFFLINE_HISTORY_WINDOW: OfflineSnapshotHistoryWindow = {
  months: 12,
  maxPerEntity: 100,
  maxTotal: 20000,
  truncated: false,
};

export function normalizeHistoryWindow(
  window?: Partial<OfflineSnapshotHistoryWindow> | null
): OfflineSnapshotHistoryWindow {
  return {
    months: window?.months ?? DEFAULT_OFFLINE_HISTORY_WINDOW.months,
    maxPerEntity: window?.maxPerEntity ?? DEFAULT_OFFLINE_HISTORY_WINDOW.maxPerEntity,
    maxTotal: window?.maxTotal ?? DEFAULT_OFFLINE_HISTORY_WINDOW.maxTotal,
    truncated: window?.truncated ?? DEFAULT_OFFLINE_HISTORY_WINDOW.truncated,
  };
}

export const OFFLINE_SNAPSHOT_HISTORY_KINDS = ["created", "moved", "updated", "imported", "duplicated"] as const;
export const OFFLINE_SNAPSHOT_HISTORY_SOURCES = ["web", "api", "mcp", "app", "import", "system"] as const;
export const OFFLINE_SNAPSHOT_HISTORY_ACTOR_KINDS = ["user", "system"] as const;

export type OfflineSnapshotHistoryKind = (typeof OFFLINE_SNAPSHOT_HISTORY_KINDS)[number];
export type OfflineSnapshotHistorySource = (typeof OFFLINE_SNAPSHOT_HISTORY_SOURCES)[number];
export type OfflineSnapshotHistoryActorKind = (typeof OFFLINE_SNAPSHOT_HISTORY_ACTOR_KINDS)[number];

/** Maps the retired offline source in older snapshots to the current app source. */
export function normalizeOfflineSnapshotHistorySource(source: string): string {
  return source === "offline" ? "app" : source;
}

export interface OfflineSnapshotHistoryActor {
  id?: string | null;
  name: string;
  kind: OfflineSnapshotHistoryActorKind;
}

/** One REST entity history event plus the entity it belongs to in the flat snapshot list. */
export interface OfflineSnapshotHistoryEvent {
  entityId: string;
  id: string;
  revisionId: string;
  occurredAt: string;
  kind: OfflineSnapshotHistoryKind;
  source: OfflineSnapshotHistorySource;
  actor: OfflineSnapshotHistoryActor;
  payload: Record<string, unknown>;
}

export interface OfflineLabelSettings {
  showDescription: boolean;
  showTags: boolean;
  showLocation: boolean;
}

export const DEFAULT_LABEL_SETTINGS: OfflineLabelSettings = {
  showDescription: false,
  showTags: false,
  showLocation: true,
};

export function normalizeLabelSettings(settings?: Partial<OfflineLabelSettings> | null): OfflineLabelSettings {
  return {
    showDescription: settings?.showDescription ?? DEFAULT_LABEL_SETTINGS.showDescription,
    showTags: settings?.showTags ?? DEFAULT_LABEL_SETTINGS.showTags,
    showLocation: settings?.showLocation ?? DEFAULT_LABEL_SETTINGS.showLocation,
  };
}

export interface OfflineSnapshotCollection {
  id: string;
  name: string;
  currency: string;
  legacyLabelOrigins: string[];
  /** Optional in older snapshots; validation substitutes the collection defaults. */
  labelSettings?: OfflineLabelSettings;
}

export interface OfflineSnapshotWrite {
  contractVersion: typeof OFFLINE_CONTRACT_VERSION;
  stateRevision: number;
  instanceEpoch: string;
  membershipId: string;
}

export interface OfflineSnapshotTag {
  id: string;
  /** Opaque record version; present on write-prepared snapshots. */
  version?: string;
  parentId: string | null;
  name: string;
  description: string;
  color: string;
  icon: string;
}

export interface OfflineSnapshotEntityType {
  id: string;
  version?: string;
  name: string;
  description: string;
  isLocation: boolean;
  icon: string;
  /** Normalized to null for older snapshots that omit the field. */
  defaultTemplateId?: string | null;
}

export interface OfflineSnapshotField {
  id: string;
  type: string;
  name: string;
  textValue: string;
  numberValue: number;
  booleanValue: boolean;
  timeValue: string | null;
}

export interface OfflineSnapshotAttachment {
  id: string;
  version?: string;
  kind: "original" | "thumbnail";
  parentAttachmentId?: string;
  type: string;
  primary: boolean;
  title: string;
  mimeType: string;
  sizeBytes: number;
  externalLink: boolean;
  url: string | null;
  thumbnailId?: string | null;
}

export interface OfflineSnapshotEntity {
  id: string;
  version?: string;
  assetId: string;
  name: string;
  description: string;
  notes: string;
  quantity: number;
  insured: boolean;
  archived: boolean;
  createdAt: string;
  updatedAt: string;
  syncChildEntityLocations?: boolean;
  parentId: string | null;
  locationId: string | null;
  entityTypeId: string | null;
  tagIds: string[];
  serialNumber: string;
  modelNumber: string;
  manufacturer: string;
  purchaseDate: string | null;
  purchaseFrom: string;
  purchasePrice: number;
  soldDate: string | null;
  soldTo: string;
  soldPrice: number;
  soldNotes: string;
  lifetimeWarranty: boolean;
  warrantyExpires: string | null;
  warrantyDetails: string;
  fields: OfflineSnapshotField[];
  attachments: OfflineSnapshotAttachment[];
}

export interface OfflineSnapshotTemplate {
  id: string;
  version?: string;
  name: string;
  description: string;
  notes: string;
  defaultQuantity: number;
  defaultInsured: boolean;
  defaultName: string;
  defaultDescription: string;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultLifetimeWarranty: boolean;
  defaultWarrantyDetails: string;
  defaultLocationId: string | null;
  defaultTagIds: string[];
  includeWarrantyFields: boolean;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  fields: OfflineSnapshotField[];
}

export interface OfflineSnapshotMaintenanceEntry {
  id: string;
  version?: string;
  entityId: string;
  completedDate: string | null;
  scheduledDate: string | null;
  name: string;
  description: string;
  cost: string;
}

export interface OfflineSnapshotV1 {
  contractVersion: typeof OFFLINE_CONTRACT_VERSION;
  snapshotVersion: string;
  collectionId: string;
  capturedAt: string;
  /** Present only for a write-prepared snapshot accepted by write contract v1. */
  write?: OfflineSnapshotWrite;
  collection: OfflineSnapshotCollection;
  tags: OfflineSnapshotTag[];
  entityTypes: OfflineSnapshotEntityType[];
  entities: OfflineSnapshotEntity[];
  templates?: OfflineSnapshotTemplate[];
  maintenanceEntries?: OfflineSnapshotMaintenanceEntry[];
  /** Optional in older snapshots; validation normalizes absence to an empty list. */
  history?: OfflineSnapshotHistoryEvent[];
  /** Optional in older snapshots; validation normalizes absence to the default window. */
  historyWindow?: OfflineSnapshotHistoryWindow;
}

/**
 * Narrow a validated snapshot to the complete write-prepared shape. Only this
 * shape carries versions and may enable offline writes.
 */
export interface OfflineWritePreparedSnapshotV1 extends OfflineSnapshotV1 {
  write: OfflineSnapshotWrite;
  templates: OfflineSnapshotTemplate[];
  maintenanceEntries: OfflineSnapshotMaintenanceEntry[];
}

function hasOpaqueVersion(value: string | undefined): value is string {
  return typeof value === "string" && value.length > 0;
}

export function isWritePreparedSnapshot(
  snapshot: OfflineSnapshotV1 | null | undefined
): snapshot is OfflineWritePreparedSnapshotV1 {
  if (!snapshot || !snapshot.write || snapshot.write.contractVersion !== OFFLINE_CONTRACT_VERSION) {
    return false;
  }
  const write = snapshot.write;
  if (!Number.isInteger(write.stateRevision) || write.stateRevision < 0) {
    return false;
  }
  if (!write.instanceEpoch || !write.membershipId) {
    return false;
  }
  if (!Array.isArray(snapshot.templates) || !Array.isArray(snapshot.maintenanceEntries)) {
    return false;
  }
  if (!snapshot.tags.every(tag => hasOpaqueVersion(tag.version))) {
    return false;
  }
  if (
    !snapshot.entityTypes.every(
      entityType => hasOpaqueVersion(entityType.version) && entityType.defaultTemplateId !== undefined
    )
  ) {
    return false;
  }
  if (
    !snapshot.entities.every(
      entity =>
        hasOpaqueVersion(entity.version) && entity.attachments.every(attachment => hasOpaqueVersion(attachment.version))
    )
  ) {
    return false;
  }
  if (!snapshot.templates.every(template => hasOpaqueVersion(template.version))) {
    return false;
  }
  return snapshot.maintenanceEntries.every(entry => hasOpaqueVersion(entry.version));
}

export interface OfflineFileSelection {
  /** Original attachments are downloaded by attachment type (for example "photo"). */
  originalTypes: string[];
  /** Individually selected original attachment IDs; survive disabling a type. */
  originalIds: string[];
}

export const DEFAULT_FILE_SELECTION: OfflineFileSelection = {
  originalTypes: [],
  originalIds: [],
};

export interface OfflineScope {
  /** Stable identifier of the application deployment/instance, never user input. */
  instanceId: string;
  /** Immutable user or local profile identifier (server user UUID), never email. */
  principalId: string;
  collectionId: string;
}

export type TemporaryRefusalCode =
  "personal_data_consent_required" | "personal_data_consent_unavailable" | "collection_suspended";

export type FinalRefusalCode = "collection_access_lost";

export type OfflineVisibility = "visible" | "hidden";

export type OfflineAccessStatus = "confirmed" | "temporary_refusal" | "final_refusal" | "unverified";

export type OfflineDisplayStatus = "online" | "offline" | "syncing";

export type OfflineWritePauseReason =
  "session_unverified" | "membership_changed" | "incompatible_server" | "temporary_refusal" | null;

export type OfflineFileSyncError =
  | "quota_exceeded"
  | "interrupted"
  | "file_unavailable"
  | "session_unverified"
  | "temporary_refusal"
  | "final_refusal"
  | "invalid_request";

export type SnapshotOutcome =
  | {
      kind: "confirmed";
      snapshot: OfflineSnapshotV1;
      /** False when the server snapshot omitted history (an older server). */
      historyAvailable?: boolean;
    }
  | {
      kind: "temporary_refusal";
      code: TemporaryRefusalCode;
    }
  | {
      kind: "final_refusal";
      code: FinalRefusalCode;
    }
  | {
      kind: "session_unverified";
    }
  | {
      kind: "invalid_request";
    }
  | {
      kind: "unknown";
      reason: string;
      status?: number;
      retryAfter?: string | null;
    };

export type OfflineFileDownloadOutcome =
  | {
      kind: "completed";
      blob: Blob;
      mimeType: string;
      sizeBytes: number;
    }
  | {
      kind: "temporary_refusal";
      code: TemporaryRefusalCode;
    }
  | {
      kind: "final_refusal";
      code: FinalRefusalCode;
    }
  | {
      kind: "session_unverified";
    }
  | {
      kind: "file_unavailable";
    }
  | {
      kind: "invalid_request";
    }
  | {
      kind: "unknown";
      reason: string;
      status?: number;
      retryAfter?: string | null;
    };

export type OfflineFileSyncOutcome =
  | {
      kind: "completed";
      downloaded: number;
      skipped: number;
    }
  | {
      kind: "temporary_refusal";
      code: TemporaryRefusalCode;
      applied: boolean;
    }
  | {
      kind: "final_refusal";
      code: FinalRefusalCode;
      applied: boolean;
    }
  | {
      kind: "session_unverified";
    }
  | {
      kind: "file_unavailable";
    }
  | {
      kind: "invalid_request";
    }
  | {
      kind: "quota_exceeded";
    }
  | {
      kind: "interrupted";
      reason: string;
    }
  | {
      kind: "skipped";
      reason: "not_saved" | "hidden" | "principal_changed" | "superseded";
    };

export type SnapshotCheckOutcome =
  | {
      kind: "confirmed";
      snapshot: OfflineSnapshotV1;
      applied: boolean;
    }
  | {
      kind: "temporary_refusal";
      code: TemporaryRefusalCode;
      applied: boolean;
    }
  | {
      kind: "final_refusal";
      code: FinalRefusalCode;
      applied: boolean;
    }
  | {
      kind: "session_unverified";
    }
  | {
      kind: "invalid_request";
    }
  | {
      kind: "unknown";
      reason: string;
      status?: number;
      retryAfter?: string | null;
    }
  | {
      kind: "skipped";
      reason: "not_saved" | "principal_changed" | "superseded";
    };

export interface OfflineCollectionState {
  collectionId: string;
  /** The three visible PWA modes from the contract. */
  status: OfflineDisplayStatus;
  /** True when a collection record (visible or temporarily hidden) exists. */
  saved: boolean;
  /** True when an application instance still has this principal active. */
  principalActive: boolean;
  /** Last confirmed/effective visibility of the local copy. */
  visibility: OfflineVisibility | null;
  /** Read route availability: only a visible copy may be read. */
  readAvailable: boolean;
  /** Active metadata is present (even while temporarily hidden). */
  dataReady: boolean;
  /** Every selected file is committed; tracked separately from dataReady. */
  filesReady: boolean;
  accessStatus: OfflineAccessStatus;
  hiddenReason: TemporaryRefusalCode | null;
  syncing: boolean;
  snapshotVersion: string | null;
  capturedAt: string | null;
  confirmedAt: string | null;
  requiredFileCount: number;
  committedFileCount: number;
  /** A real file transfer is running for this collection. */
  filesSyncing: boolean;
  /** Bytes committed for required files plus progress of the current file. */
  downloadedBytes: number;
  /** Required file bytes from metadata/committed sizes; advisory when unknown. */
  requiredBytes: number;
  /** File currently being downloaded, if any. */
  downloadingFileId: string | null;
  /** Files whose last transfer failed and remain uncommitted. */
  failedFileIds: string[];
  /** Last file-transfer problem; cleared when a new attempt starts. */
  fileSyncError: OfflineFileSyncError | null;
  lastOutcome: SnapshotCheckOutcome["kind"] | null;
  /** A visible copy whose validated snapshot carries the complete write basis. */
  writePrepared: boolean;
  /** Non-null when the last snapshot was incompatible for offline writes. */
  writeCompatibility: "incompatible_write" | null;
  /** Why new local work and/or sending is stopped right now, if at all. */
  writePausedReason: OfflineWritePauseReason;
  /** Outstanding and accepted operation counts for this visible copy. */
  queueCounts: OfflineQueueCounts;
  /** A command request is currently in flight for this collection. */
  writesSyncing: boolean;
}
