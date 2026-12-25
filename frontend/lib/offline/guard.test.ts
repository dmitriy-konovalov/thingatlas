import { describe, expect, test } from "vitest";
import {
  isBlockedApiWrite,
  isOfflineWriteBlocked,
  isOnlineOnlyDialogId,
  isPreparedOfflineOnlineOnlyBlocked,
  isPreparedOfflineOnlineOnlyRoute,
  isWriteDialogId,
  isWriteOrAdminRoute,
  readOnlyRedirectPath,
} from "./guard";
import type { OfflineCollectionState } from "./types";

function makeState(overrides: Partial<OfflineCollectionState> = {}): OfflineCollectionState {
  return {
    collectionId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    status: "online",
    saved: true,
    principalActive: true,
    visibility: "visible",
    readAvailable: true,
    dataReady: true,
    filesReady: true,
    accessStatus: "confirmed",
    hiddenReason: null,
    syncing: false,
    snapshotVersion: "snap_1",
    capturedAt: "2026-12-21T12:00:00Z",
    confirmedAt: "2026-12-21T12:00:00Z",
    requiredFileCount: 0,
    committedFileCount: 0,
    filesSyncing: false,
    downloadedBytes: 0,
    requiredBytes: 0,
    downloadingFileId: null,
    failedFileIds: [],
    fileSyncError: null,
    lastOutcome: "confirmed",
    writePrepared: false,
    writeCompatibility: null,
    writePausedReason: null,
    queueCounts: {
      pending: 0,
      paused: 0,
      conflict: 0,
      requiresReview: 0,
      totalOutstanding: 0,
      accepted: 0,
    },
    writesSyncing: false,
    ...overrides,
  };
}

describe("offline read-only guard", () => {
  test("does not block collections without an offline copy", () => {
    expect(isOfflineWriteBlocked(null)).toBe(false);
    expect(isOfflineWriteBlocked(makeState({ saved: false, status: "offline", readAvailable: false }))).toBe(false);
  });

  test("blocks writes while syncing, offline or temporarily hidden", () => {
    expect(isOfflineWriteBlocked(makeState())).toBe(false);
    expect(isOfflineWriteBlocked(makeState({ status: "syncing", syncing: true }))).toBe(true);
    expect(isOfflineWriteBlocked(makeState({ status: "offline" }))).toBe(true);
    expect(
      isOfflineWriteBlocked(
        makeState({
          status: "offline",
          visibility: "hidden",
          readAvailable: false,
          accessStatus: "temporary_refusal",
          hiddenReason: "collection_suspended",
        })
      )
    ).toBe(true);
    expect(isOfflineWriteBlocked(makeState({ principalActive: false }))).toBe(true);
  });

  test("allows local edits for a visible write-prepared copy until a barrier pauses it", () => {
    const prepared = makeState({
      writePrepared: true,
      status: "offline",
      lastOutcome: "unknown",
    });
    expect(isOfflineWriteBlocked(prepared)).toBe(false);
    expect(isOfflineWriteBlocked({ ...prepared, status: "syncing", syncing: true })).toBe(false);
    expect(isOfflineWriteBlocked({ ...prepared, writePausedReason: "session_unverified" })).toBe(true);
    expect(isOfflineWriteBlocked({ ...prepared, writePausedReason: "membership_changed" })).toBe(true);
    expect(isOfflineWriteBlocked({ ...prepared, writePausedReason: "incompatible_server" })).toBe(true);
    expect(
      isOfflineWriteBlocked({
        ...prepared,
        visibility: "hidden",
        readAvailable: false,
        writePausedReason: "temporary_refusal",
      })
    ).toBe(true);
  });

  test("distinguishes write dialogs from read and local settings dialogs", () => {
    for (const id of [
      "create-entity",
      "create-tag",
      "create-collection",
      "join-collection",
      "create-template",
      "create-from-template",
      "update-tag",
      "update-template",
      "update-location",
      "edit-maintenance",
      "item-table-updater",
      "import",
      "wipe-inventory",
      "attachment-edit",
      "changePassword",
      "create-api-key",
      "create-app-key",
      "create-entity-type",
      "update-entity-type",
      "duplicate-temporary-settings",
    ]) {
      expect(isWriteDialogId(id), id).toBe(true);
    }

    for (const id of [
      "item-image",
      "offline-file",
      "scanner",
      "quick-menu",
      "item-table-settings",
      "duplicate-settings",
      "print-label",
      "page-qr-code",
    ]) {
      expect(isWriteDialogId(id), id).toBe(false);
    }
  });

  test("guards edit and collection administration routes but keeps read screens", () => {
    for (const path of [
      "/item/11111111-1111-4111-8111-111111111111/edit",
      "/location/11111111-1111-4111-8111-111111111111/edit",
      "/collection/members",
      "/collection/invites",
      "/collection/notifiers",
      "/collection/settings",
      "/collection/entity-types",
      "/collection/tools",
      "/collection",
    ]) {
      expect(isWriteOrAdminRoute(path), path).toBe(true);
    }

    for (const path of [
      "/home",
      "/search",
      "/items",
      "/locations",
      "/location/11111111-1111-4111-8111-111111111111",
      "/item/11111111-1111-4111-8111-111111111111",
      "/item/11111111-1111-4111-8111-111111111111/maintenance",
      "/tag/11111111-1111-4111-8111-111111111111",
      "/template/11111111-1111-4111-8111-111111111111",
      "/templates",
      "/tags",
      "/maintenance",
      "/profile",
    ]) {
      expect(isWriteOrAdminRoute(path), path).toBe(false);
    }
  });

  test("redirects guarded routes to a read-only destination", () => {
    expect(readOnlyRedirectPath("/item/entity-1/edit")).toBe("/item/entity-1");
    expect(readOnlyRedirectPath("/item/entity-1/edit?tab=1")).toBe("/item/entity-1");
    expect(readOnlyRedirectPath("/location/loc-1/edit")).toBe("/location/loc-1");
    expect(readOnlyRedirectPath("/collection/tools")).toBe("/home");
    expect(readOnlyRedirectPath("/collection")).toBe("/home");
    expect(readOnlyRedirectPath("/item/entity-1")).toBeNull();
  });

  test("refuses online-only dialogs and API writes for an offline prepared copy", () => {
    const preparedOffline = makeState({ writePrepared: true, status: "offline" });
    expect(isPreparedOfflineOnlineOnlyBlocked(preparedOffline)).toBe(true);
    expect(isPreparedOfflineOnlineOnlyBlocked(preparedOffline, true)).toBe(true);
    expect(isPreparedOfflineOnlineOnlyBlocked(makeState({ writePrepared: true, status: "online" }), false)).toBe(false);
    expect(isPreparedOfflineOnlineOnlyBlocked(makeState({ writePrepared: false, status: "offline" }), true)).toBe(
      false
    );
    expect(isPreparedOfflineOnlineOnlyBlocked({ ...preparedOffline, visibility: "hidden" }, false)).toBe(true);
    expect(isOnlineOnlyDialogId("wipe-inventory")).toBe(true);
    expect(isOnlineOnlyDialogId("import")).toBe(true);
    expect(isOnlineOnlyDialogId("create-entity")).toBe(false);
    expect(isOnlineOnlyDialogId("item-table-updater")).toBe(false);

    for (const path of [
      "/collection",
      "/collection/settings",
      "/collection/members",
      "/collection/invites",
      "/collection/tools",
    ]) {
      expect(isPreparedOfflineOnlineOnlyRoute(path), path).toBe(true);
    }
    expect(isPreparedOfflineOnlineOnlyRoute("/collection/entity-types")).toBe(false);
    expect(isPreparedOfflineOnlineOnlyRoute("/collection/notifiers")).toBe(false);
    expect(isPreparedOfflineOnlineOnlyRoute("/home")).toBe(false);
    expect(isPreparedOfflineOnlineOnlyRoute("/item/entity-1/edit")).toBe(false);
  });

  test("blocks collection writes but keeps logout and local settings sync", () => {
    expect(isBlockedApiWrite("GET", "/api/v1/entities/1")).toBe(false);
    expect(isBlockedApiWrite("POST", "/api/v1/entities")).toBe(true);
    expect(isBlockedApiWrite("PUT", "/api/v1/entities/1")).toBe(true);
    expect(isBlockedApiWrite("PATCH", "/api/v1/entities/1")).toBe(true);
    expect(isBlockedApiWrite("DELETE", "/api/v1/entities/1")).toBe(true);
    expect(isBlockedApiWrite("POST", "/api/v1/entities/1/attachments")).toBe(true);
    expect(isBlockedApiWrite("POST", "/api/v1/actions/wipe-inventory")).toBe(true);
    expect(isBlockedApiWrite("PUT", "/api/v1/groups")).toBe(true);
    expect(isBlockedApiWrite("POST", "/api/v1/offline/collections/c1/backup-kit.zip")).toBe(true);
    expect(isBlockedApiWrite("POST", "https://atlas.example/api/v1/entities")).toBe(true);
    expect(isBlockedApiWrite("POST", "/api/v1/users/self/app-keys")).toBe(true);
    expect(isBlockedApiWrite("DELETE", "/api/v1/users/self/api-keys/1")).toBe(true);

    expect(isBlockedApiWrite("POST", "/api/v1/users/logout")).toBe(false);
    expect(isBlockedApiWrite("POST", "/api/v1/users/logout/all")).toBe(false);
    expect(isBlockedApiWrite("PUT", "/api/v1/users/self/settings")).toBe(false);
  });
});
