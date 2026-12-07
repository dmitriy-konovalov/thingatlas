import type { CollectionClosureState, CommercialStatus } from "~/lib/api/types/non-generated";

export type CollectionStatusSource = {
  commercialStatus?: CommercialStatus | null;
  closure?: { state?: CollectionClosureState | null } | null;
};

export type BlockedClosureState = Exclude<CollectionClosureState, "cancelled">;

export const closureStatusKeys = {
  open: {
    label: "collection.status.closing",
    title: "collection.status.closing_title",
    body: "collection.status.closing_body",
  },
  expired: {
    label: "collection.status.closed",
    title: "collection.status.closed_title",
    body: "collection.status.closed_body",
  },
} as const satisfies Record<BlockedClosureState, { label: string; title: string; body: string }>;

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

export function collectionClosureLabelKey(closure?: CollectionClosureState | null): string | null {
  const state = blockedClosureState(closure);
  return state ? closureStatusKeys[state].label : null;
}

export function collectionClosureTitleKey(closure?: CollectionClosureState | null): string | null {
  const state = blockedClosureState(closure);
  return state ? closureStatusKeys[state].title : null;
}

export function collectionClosureBodyKey(closure?: CollectionClosureState | null): string | null {
  const state = blockedClosureState(closure);
  return state ? closureStatusKeys[state].body : null;
}
