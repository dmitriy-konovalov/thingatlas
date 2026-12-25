import type { OfflineWritePauseReason, OfflineScope } from "./types";
import type {
  OfflineOperationDraft,
  OfflineOutgoingFileInput,
  OfflineWriteBasis,
  OfflineWriteFailure,
  SaveOfflineOperationResult,
  StoredOfflineOperation,
} from "./write-queue";

/**
 * Closed set of collection-content command types from the operation matrix in
 * docs/offline-pwa-v1.md. Every other mutation remains online-only.
 */
export const OFFLINE_COMMAND_TYPES = [
  "entity.create",
  "entity.update",
  "entity.move",
  "entity.delete",
  "entity.duplicate",
  "tag.create",
  "tag.update",
  "tag.delete",
  "entityType.create",
  "entityType.update",
  "entityType.delete",
  "template.create",
  "template.update",
  "template.delete",
  "entity.createFromTemplate",
  "maintenance.create",
  "maintenance.update",
  "maintenance.delete",
  "attachment.createFile",
  "attachment.createLink",
  "attachment.update",
  "attachment.delete",
] as const;

export type OfflineCommandType = (typeof OFFLINE_COMMAND_TYPES)[number];

const OFFLINE_COMMAND_TYPE_SET = new Set<string>(OFFLINE_COMMAND_TYPES);

export function isOfflineCommandType(type: string): type is OfflineCommandType {
  return OFFLINE_COMMAND_TYPE_SET.has(type);
}

export type OfflineWriteBlockedReason =
  | "not_open"
  | "principal_changed"
  | "not_saved"
  | "hidden"
  | "incompatible_server"
  | "not_write_prepared"
  | "unsupported_operation"
  | "session_unverified"
  | "membership_changed"
  | "write_basis_mismatch"
  | "dependency_missing"
  | "dependency_blocked";

export interface OfflineWriteAvailabilityOptions {
  type?: string;
  dependsOn?: string[];
  membershipId?: string;
  instanceEpoch?: string;
}

export interface OfflineWriteAvailability {
  available: boolean;
  reason: OfflineWriteBlockedReason | null;
  /** The local copy currently has a complete validated write basis. */
  writePrepared: boolean;
  /** Copy visibility for readable local data. */
  saved: boolean;
  visible: boolean;
  scope: OfflineScope | null;
  writeBasis: OfflineWriteBasis | null;
  writePausedReason: OfflineWritePauseReason;
}

export interface OfflineWriteClient {
  checkWriteAvailability(
    collectionId: string,
    options?: OfflineWriteAvailabilityOptions
  ): Promise<OfflineWriteAvailability>;
  saveOperation(
    collectionId: string,
    draft: OfflineOperationDraft,
    outgoingFiles?: OfflineOutgoingFileInput[]
  ): Promise<SaveOfflineOperationResult>;
}

export interface OfflineWriteGatewayRequest<T = unknown> {
  collectionId: string;
  draft: OfflineOperationDraft;
  outgoingFiles?: OfflineOutgoingFileInput[];
  /**
   * Ordinary REST mutation used only when the offline command path does not
   * apply (collection without a write-prepared copy or an online-only action).
   * It is never called after a command queue attempt, so one user action can
   * never produce both a REST request and a queued command.
   */
  onlineFallback?: () => Promise<T>;
}

export type OfflineWriteGatewayResult<T = unknown> =
  | {
      kind: "queued";
      saved: true;
      operation: StoredOfflineOperation;
      availability: OfflineWriteAvailability;
    }
  | {
      kind: "online";
      saved: false;
      result: T;
      availability: OfflineWriteAvailability;
    }
  | {
      kind: "failed";
      saved: false;
      reason: OfflineWriteFailure | OfflineWriteBlockedReason | "online_fallback_unavailable";
      availability: OfflineWriteAvailability;
    };

/**
 * Only collections without a write-prepared copy (or online-only actions) may
 * use the ordinary REST fallback. Paused, hidden, expired-session, membership
 * and dependency states must never fall through to REST.
 */
export function supportsOnlineFallback(availability: Pick<OfflineWriteAvailability, "available" | "reason">): boolean {
  if (availability.available) {
    return false;
  }
  switch (availability.reason) {
    case "not_saved":
    case "not_write_prepared":
    case "unsupported_operation":
      return true;
    default:
      return false;
  }
}

/**
 * Single client write path for a supported action. A visible write-prepared
 * collection always saves a durable command, even while online; only when no
 * command path applies does it invoke the ordinary REST fallback. Queue
 * failures stay failures and never fall through to REST.
 */
export async function submitCollectionWrite<T = unknown>(
  client: OfflineWriteClient | null,
  request: OfflineWriteGatewayRequest<T>
): Promise<OfflineWriteGatewayResult<T>> {
  if (!client) {
    const availability: OfflineWriteAvailability = {
      available: false,
      reason: "not_open",
      writePrepared: false,
      saved: false,
      visible: false,
      scope: null,
      writeBasis: null,
      writePausedReason: null,
    };
    if (request.onlineFallback) {
      return { kind: "online", saved: false, result: await request.onlineFallback(), availability };
    }
    return { kind: "failed", saved: false, reason: "not_open", availability };
  }

  const availability = await client.checkWriteAvailability(request.collectionId, {
    type: request.draft.type,
    dependsOn: request.draft.dependsOn,
    membershipId: request.draft.membershipId,
    instanceEpoch: request.draft.instanceEpoch,
  });

  if (availability.available) {
    const saved = await client.saveOperation(request.collectionId, request.draft, request.outgoingFiles);
    if (saved.saved && saved.operation) {
      return { kind: "queued", saved: true, operation: saved.operation, availability };
    }
    return {
      kind: "failed",
      saved: false,
      reason: saved.reason ?? "transaction_failed",
      availability,
    };
  }

  if (supportsOnlineFallback(availability)) {
    if (!request.onlineFallback) {
      return {
        kind: "failed",
        saved: false,
        reason: "online_fallback_unavailable",
        availability,
      };
    }
    return {
      kind: "online",
      saved: false,
      result: await request.onlineFallback(),
      availability,
    };
  }

  return {
    kind: "failed",
    saved: false,
    reason: availability.reason ?? "not_write_prepared",
    availability,
  };
}
