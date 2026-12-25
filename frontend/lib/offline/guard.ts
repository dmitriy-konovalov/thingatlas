import type { OfflineCollectionState } from "./types";

const WRITE_DIALOG_IDS = new Set([
  "create-entity",
  "create-tag",
  "create-collection",
  "join-collection",
  "confirm-preparation",
  "create-group-invite",
  "create-notifier",
  "create-template",
  "create-from-template",
  "update-tag",
  "update-template",
  "update-location",
  "edit-maintenance",
  "item-table-updater",
  "import",
  "product-import",
  "wipe-inventory",
  "attachment-edit",
  "changePassword",
  "create-api-key",
  "create-app-key",
  "create-entity-type",
  "update-entity-type",
  "duplicate-temporary-settings",
]);

const READ_ONLY_ALLOWED_WRITE_PATHS = [
  /^\/api\/v1\/users\/logout\/?$/,
  /^\/api\/v1\/users\/logout\/all\/?$/,
  /^\/api\/v1\/users\/self\/settings\/?$/,
];

const MUTATING_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

/**
 * Read-only decision for the UI guard. Collections without an offline copy
 * keep ordinary online behavior. A visible write-prepared copy accepts local
 * commands in online, offline and syncing states until an explicit session,
 * membership, incompatibility or refusal barrier pauses it.
 */
export function isOfflineWriteBlocked(state: OfflineCollectionState | null | undefined): boolean {
  if (!state || !state.saved) {
    return false;
  }
  if (!state.principalActive || !state.readAvailable || state.visibility !== "visible") {
    return true;
  }
  if (state.writePrepared) {
    return state.writePausedReason !== null;
  }
  return state.status !== "online";
}

/** True when the browser reports no usable network connection. */
export function isBrowserOffline(): boolean {
  return typeof navigator !== "undefined" && !navigator.onLine;
}

const ONLINE_ONLY_DIALOG_IDS = new Set([
  "create-collection",
  "join-collection",
  "confirm-preparation",
  "create-group-invite",
  "create-notifier",
  "import",
  "product-import",
  "wipe-inventory",
  "changePassword",
  "create-api-key",
  "create-app-key",
]);

/** Online-only administrative dialogs stay unavailable while a prepared copy is offline. */
export function isOnlineOnlyDialogId(dialogId: string): boolean {
  return ONLINE_ONLY_DIALOG_IDS.has(dialogId);
}

/**
 * Prepared copies accept local domain commands offline, but online-only
 * actions (wipe inventory, tools, import/export, access and credential
 * settings) must reach the server and are refused when the connection or
 * confirmed server state is unavailable.
 */
export function isPreparedOfflineOnlineOnlyBlocked(
  state: OfflineCollectionState | null | undefined,
  browserOffline: boolean = isBrowserOffline()
): boolean {
  if (!state || !state.saved || !state.writePrepared) {
    return false;
  }
  if (!state.principalActive || !state.readAvailable || state.visibility !== "visible") {
    return true;
  }
  return browserOffline || state.status === "offline";
}

export function isWriteDialogId(dialogId: string): boolean {
  return WRITE_DIALOG_IDS.has(dialogId);
}

function cleanRoutePath(path: string): string {
  return path.split(/[?#]/, 1)[0] ?? path;
}

function editRoute(path: string): { kind: "item" | "location"; id: string } | null {
  const match = /^\/(item|location)\/([^/]+)\/edit\/?$/.exec(path);
  if (!match) {
    return null;
  }
  return { kind: match[1] as "item" | "location", id: match[2]! };
}

function isCollectionAdminPath(path: string): boolean {
  return path === "/collection" || path.startsWith("/collection/");
}

const ONLINE_ONLY_COLLECTION_PATHS = new Set([
  "/collection",
  "/collection/settings",
  "/collection/members",
  "/collection/invites",
  "/collection/notifiers",
  "/collection/tools",
]);

/** Collection-level/admin screens that remain online-only in a prepared copy. */
export function isPreparedOfflineOnlineOnlyRoute(path: string): boolean {
  const cleanPath = cleanRoutePath(path).replace(/\/+$/, "") || "/";
  return ONLINE_ONLY_COLLECTION_PATHS.has(cleanPath);
}

export function preparedOfflineOnlineOnlyRedirectPath(path: string): string | null {
  return isPreparedOfflineOnlineOnlyRoute(path) ? "/home" : null;
}

export function isWriteOrAdminRoute(path: string): boolean {
  const cleanPath = cleanRoutePath(path);
  return editRoute(cleanPath) !== null || isCollectionAdminPath(cleanPath);
}

export function readOnlyRedirectPath(path: string): string | null {
  const cleanPath = cleanRoutePath(path);
  const edit = editRoute(cleanPath);
  if (edit) {
    return `/${edit.kind}/${edit.id}`;
  }
  if (isCollectionAdminPath(cleanPath)) {
    return "/home";
  }
  return null;
}

function requestPath(url: string): string {
  try {
    return new URL(url, "http://localhost").pathname;
  } catch {
    return url.split(/[?#]/, 1)[0] ?? url;
  }
}

export function isBlockedApiWrite(method: string, url: string): boolean {
  if (!MUTATING_METHODS.has(method.toUpperCase())) {
    return false;
  }
  const path = requestPath(url);
  return !READ_ONLY_ALLOWED_WRITE_PATHS.some(pattern => pattern.test(path));
}
