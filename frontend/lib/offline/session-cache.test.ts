import { IDBFactory } from "fake-indexeddb";
import { describe, expect, test } from "vitest";
import {
  COLLECTION_A,
  COLLECTION_B,
  INSTANCE_ID,
  USER_A,
  USER_B,
  makeSnapshot,
} from "../../test/support/offline-fixtures";
import { OfflineStore } from "./store";
import { clearCachedUser, readCachedUser, storeCachedUser } from "./session-cache";
import type { UserOut } from "../api/types/data-contracts";

function makeStorage() {
  const values = new Map<string, string>();
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    removeItem: (key: string) => {
      values.delete(key);
    },
  };
}

const user: UserOut = {
  id: USER_A,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

describe("offline session cache", () => {
  test("stores only the documented user identity for the matching instance", () => {
    const storage = makeStorage();
    storeCachedUser(INSTANCE_ID, { ...user, token: "secret" } as UserOut, storage);

    expect(readCachedUser(INSTANCE_ID, storage)).toEqual(user);
    expect(readCachedUser("another-origin", storage)).toBeNull();
    expect(JSON.stringify(storage.getItem("homebox/offline/session"))).not.toContain("secret");

    clearCachedUser(storage);
    expect(readCachedUser(INSTANCE_ID, storage)).toBeNull();
  });

  test("ignores malformed or incompatible cached sessions", () => {
    const storage = makeStorage();
    storage.setItem("homebox/offline/session", "{not json");
    expect(readCachedUser(INSTANCE_ID, storage)).toBeNull();

    storage.setItem("homebox/offline/session", JSON.stringify({ instanceId: INSTANCE_ID, user: { name: "no id" } }));
    expect(readCachedUser(INSTANCE_ID, storage)).toBeNull();
  });
});

describe("offline store saved collection listing", () => {
  test("reports the active principal and saved collection IDs for that principal", async () => {
    const factory = new IDBFactory();
    const store = await OfflineStore.open({ indexedDB: factory });
    try {
      expect(await store.getActivePrincipal(INSTANCE_ID)).toBeNull();
      expect(await store.listSavedCollectionIds(INSTANCE_ID, USER_A)).toEqual([]);

      await store.activatePrincipal(INSTANCE_ID, USER_A);
      expect(await store.getActivePrincipal(INSTANCE_ID)).toBe(USER_A);

      for (const collectionId of [COLLECTION_A, COLLECTION_B]) {
        const scope = { instanceId: INSTANCE_ID, principalId: USER_A, collectionId };
        const base = await store.beginSnapshotCheck(scope);
        expect(base).not.toBeNull();
        await store.stageSnapshot(
          scope,
          `stage-${collectionId}`,
          makeSnapshot(collectionId, `snap-${collectionId}`),
          base!,
          "2026-12-21T12:00:00Z"
        );
        expect(
          (await store.publishStagedSnapshot(scope, `stage-${collectionId}`, base!, "2026-12-21T12:00:00Z")).applied
        ).toBe(true);
      }

      expect((await store.listSavedCollectionIds(INSTANCE_ID, USER_A)).sort()).toEqual(
        [COLLECTION_A, COLLECTION_B].sort()
      );
      expect(await store.listSavedCollectionIds(INSTANCE_ID, USER_B)).toEqual([]);

      await store.clearPrincipal(INSTANCE_ID, USER_A);
      expect(await store.getActivePrincipal(INSTANCE_ID)).toBeNull();
      expect(await store.listSavedCollectionIds(INSTANCE_ID, USER_A)).toEqual([]);
    } finally {
      store.close();
    }
  });
});
