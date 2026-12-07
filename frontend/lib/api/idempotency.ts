/**
 * Idempotency keys for member removal requests.
 *
 * A removal is retried with the same key until the server gives a definitive
 * answer. The key is scoped to the collection (tenant) and member ID so a
 * retry can never be replayed against a different membership, and it is kept
 * in local storage so a page reload after an uncertain failure still retries
 * the original operation. A definitive answer clears the key, so removing the
 * member again later (for example after a new invitation) starts a new
 * operation.
 */

const STORAGE_PREFIX = "homebox/membership-revocation";

const inMemoryKeys = new Map<string, string>();

function storageKey(tenantId: string, userId: string): string {
  return `${STORAGE_PREFIX}/${encodeURIComponent(tenantId)}/${encodeURIComponent(userId)}`;
}

/**
 * Read the key persisted for this membership. When local storage is readable,
 * it is the source of truth across tabs: an absent value means another tab
 * already completed the removal, so a stale in-memory key must not be reused.
 */
function readStoredKey(name: string): { storage: Storage | null; key: string | null; readable: boolean } {
  let storage: Storage | null;

  try {
    storage = globalThis.localStorage ?? null;
  } catch {
    return { storage: null, key: null, readable: false };
  }

  if (!storage) {
    return { storage: null, key: null, readable: false };
  }

  try {
    return { storage, key: storage.getItem(name), readable: true };
  } catch {
    return { storage: null, key: null, readable: false };
  }
}

/** Generate a UUID v4 from `crypto.getRandomValues`, which also works on HTTP. */
function generateUuid(): string {
  const cryptoApi = globalThis.crypto;

  if (typeof cryptoApi?.getRandomValues !== "function") {
    throw new Error("Unable to generate an idempotency key: secure randomness is unavailable");
  }

  const bytes = new Uint8Array(16);
  cryptoApi.getRandomValues(bytes);

  // RFC 4122 version 4 variant.
  bytes[6] = ((bytes[6] ?? 0) & 0x0f) | 0x40;
  bytes[8] = ((bytes[8] ?? 0) & 0x3f) | 0x80;

  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");

  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

export function createIdempotencyKey(): string {
  try {
    if (typeof globalThis.crypto?.randomUUID === "function") {
      return globalThis.crypto.randomUUID();
    }
  } catch {
    // Fall through to the portable generator.
  }

  return generateUuid();
}

/**
 * Return the key for removing `userId` from the collection `tenantId`,
 * creating and persisting one when this membership has no pending removal.
 */
export function membershipRemovalIdempotencyKey(tenantId: string, userId: string): string {
  const name = storageKey(tenantId, userId);
  const stored = readStoredKey(name);

  if (stored.readable) {
    if (stored.key) {
      inMemoryKeys.set(name, stored.key);
      return stored.key;
    }

    // Storage is authoritative and has no pending key, so drop a stale
    // in-memory value left by an earlier state in this tab.
    inMemoryKeys.delete(name);
  } else {
    const inMemory = inMemoryKeys.get(name);
    if (inMemory) {
      return inMemory;
    }
  }

  const key = createIdempotencyKey();
  inMemoryKeys.set(name, key);

  if (stored.readable) {
    try {
      stored.storage?.setItem(name, key);
    } catch {
      // Keep the in-memory key for this page session.
    }
  }

  return key;
}

/**
 * Forget the key once the server gave a definitive answer. Only the key that
 * produced the answer is removed: a late response for an old attempt must not
 * clear a newer pending key created after an earlier retry succeeded.
 */
export function clearMembershipRemovalIdempotencyKey(tenantId: string, userId: string, key: string): void {
  const name = storageKey(tenantId, userId);

  if (inMemoryKeys.get(name) === key) {
    inMemoryKeys.delete(name);
  }

  const stored = readStoredKey(name);
  if (!stored.readable || stored.key !== key) {
    return;
  }

  try {
    stored.storage?.removeItem(name);
  } catch {
    // Nothing else to clear.
  }
}
