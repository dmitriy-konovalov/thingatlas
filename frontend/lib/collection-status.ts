import type { CollectionClosureState, CommercialStatus } from "~/lib/api/types/non-generated";

export type CollectionStatusSource = {
  commercialStatus?: CommercialStatus | null;
  closure?: { state?: CollectionClosureState | null } | null;
};

export type BlockedClosureState = Exclude<CollectionClosureState, "cancelled">;

export type CollectionAvailability =
  | { kind: "ready" }
  | {
      kind: "unavailable";
      reason: "unconfirmed" | "inactive" | "closing";
      labelKey: string;
      bodyKey: string;
    }
  | {
      kind: "forbidden";
      reason: "closed";
      labelKey: string;
      bodyKey: string;
    };

/**
 * Maps internal commercial and closure states to the user-facing availability.
 * A normal collection has no status UI at all.
 */
export function collectionAvailability(collection?: CollectionStatusSource | null): CollectionAvailability {
  const closure = blockedClosureState(collection?.closure?.state);
  if (closure === "open") {
    return {
      kind: "unavailable",
      reason: "closing",
      labelKey: "collection.availability.closing",
      bodyKey: "collection.availability.closing_body",
    };
  }
  if (closure === "expired") {
    return {
      kind: "forbidden",
      reason: "closed",
      labelKey: "collection.availability.closed",
      bodyKey: "collection.availability.closed_body",
    };
  }
  switch (collection?.commercialStatus) {
    case "unconfirmed":
      return {
        kind: "unavailable",
        reason: "unconfirmed",
        labelKey: "collection.availability.unconfirmed",
        bodyKey: "collection.availability.unconfirmed_body",
      };
    case "inactive":
      return {
        kind: "unavailable",
        reason: "inactive",
        labelKey: "collection.availability.inactive",
        bodyKey: "collection.availability.inactive_body",
      };
    default:
      return { kind: "ready" };
  }
}

/**
 * A hosted collection blocks ordinary access until the owner has a fresh
 * commercial scope and again while that scope is not active. Self-hosted
 * collections report no commercial status and are never blocked.
 */
export function isCommercialStatusBlocked(status?: CommercialStatus | null): boolean {
  return status === "inactive" || status === "unconfirmed";
}

/**
 * An operator-confirmed closure stops ordinary access independently of
 * commercial rights. It stays blocking after the export window ends; only an
 * explicit cancellation clears it.
 */
export function blockedClosureState(closure?: CollectionClosureState | null): BlockedClosureState | null {
  return closure === "open" || closure === "expired" ? closure : null;
}

export function isCollectionClosureBlocked(closure?: CollectionClosureState | null): boolean {
  return blockedClosureState(closure) !== null;
}

export function isCollectionAccessBlocked(
  status?: CommercialStatus | null,
  closure?: CollectionClosureState | null
): boolean {
  return isCommercialStatusBlocked(status) || isCollectionClosureBlocked(closure);
}

export function isCollectionBlocked(collection?: CollectionStatusSource | null): boolean {
  return isCollectionAccessBlocked(collection?.commercialStatus, collection?.closure?.state);
}

/**
 * Exports stay available to the owner during an open or cancelled closure.
 * Once the closure window has ended, both creation and download are refused,
 * so the client must not offer the action.
 */
export function isCollectionExportAvailable(collection?: CollectionStatusSource | null): boolean {
  return collection?.closure?.state !== "expired";
}
