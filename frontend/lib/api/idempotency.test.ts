import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  clearMembershipRemovalIdempotencyKey,
  createIdempotencyKey,
  membershipRemovalIdempotencyKey,
} from "./idempotency";

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

function memoryStorage(): Storage {
  const data = new Map<string, string>();

  return {
    get length() {
      return data.size;
    },
    clear() {
      data.clear();
    },
    getItem(key: string) {
      return data.get(key) ?? null;
    },
    key(index: number) {
      return Array.from(data.keys())[index] ?? null;
    },
    removeItem(key: string) {
      data.delete(key);
    },
    setItem(key: string, value: string) {
      data.set(key, String(value));
    },
  };
}

describe("membership removal idempotency keys", () => {
  beforeEach(() => {
    vi.stubGlobal("localStorage", memoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  test("returns a UUID", () => {
    expect(createIdempotencyKey()).toMatch(UUID_V4);
  });

  test("generates a UUID without crypto.randomUUID (insecure self-hosted HTTP)", () => {
    vi.stubGlobal("crypto", {
      getRandomValues(array: Uint8Array) {
        array.forEach((_, index) => {
          array[index] = index;
        });
        return array;
      },
    });

    const key = createIdempotencyKey();

    expect(key).toMatch(UUID_V4);
    expect(key[14]).toBe("4");
  });

  test("keeps the same key for the same collection and member across reloads", async () => {
    const first = membershipRemovalIdempotencyKey("collection-1", "member-1");

    vi.resetModules();
    const reloaded = await import("./idempotency");

    expect(reloaded.membershipRemovalIdempotencyKey("collection-1", "member-1")).toBe(first);
  });

  test("scopes keys to the collection and member", () => {
    const key = membershipRemovalIdempotencyKey("collection-1", "member-1");

    expect(membershipRemovalIdempotencyKey("collection-2", "member-1")).not.toBe(key);
    expect(membershipRemovalIdempotencyKey("collection-1", "member-2")).not.toBe(key);
  });

  test("creates a new key after the previous operation is cleared", () => {
    const first = membershipRemovalIdempotencyKey("collection-1", "member-1");
    clearMembershipRemovalIdempotencyKey("collection-1", "member-1", first);

    expect(membershipRemovalIdempotencyKey("collection-1", "member-1")).not.toBe(first);
  });

  test("ignores a clear for a different (older) key", () => {
    const first = membershipRemovalIdempotencyKey("collection-1", "member-1");
    clearMembershipRemovalIdempotencyKey("collection-1", "member-1", "another-key");

    expect(membershipRemovalIdempotencyKey("collection-1", "member-1")).toBe(first);
  });

  test("does not write to storage when a key is already persisted", () => {
    const storage = memoryStorage();
    vi.stubGlobal("localStorage", storage);
    const setItem = vi.spyOn(storage, "setItem");

    const first = membershipRemovalIdempotencyKey("collection-read", "member-read");
    setItem.mockClear();

    expect(membershipRemovalIdempotencyKey("collection-read", "member-read")).toBe(first);
    expect(setItem).not.toHaveBeenCalled();
  });

  test("prefers readable storage over stale in-memory state", () => {
    const first = membershipRemovalIdempotencyKey("collection-stale", "member-stale");

    // Another tab completed the removal and removed the pending key.
    localStorage.clear();

    expect(membershipRemovalIdempotencyKey("collection-stale", "member-stale")).not.toBe(first);
  });

  test("falls back to in-memory keys when storage is unavailable", () => {
    vi.stubGlobal("localStorage", undefined);

    const first = membershipRemovalIdempotencyKey("collection-memory", "member-memory");

    expect(membershipRemovalIdempotencyKey("collection-memory", "member-memory")).toBe(first);
  });
});
