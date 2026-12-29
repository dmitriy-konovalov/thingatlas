import { nextTick, ref } from "vue";
import { describe, expect, test, vi } from "vitest";
import type { OfflineCollectionState, OfflineQueueSummary } from "~~/lib/offline";
import { useOfflineRefresh, useOfflineViewVersion } from "./use-offline-view-version";

const harness = vi.hoisted(() => ({
  offline: null as unknown,
}));

vi.mock("./use-offline-mode", () => ({
  useOfflineMode: () => harness.offline,
}));

function makeState(overrides: Partial<OfflineCollectionState> = {}): OfflineCollectionState {
  return {
    collectionId: "collection-a",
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
    snapshotVersion: "snap-1",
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
    writePrepared: true,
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

function makeQueueSummary(overrides: Partial<OfflineQueueSummary> = {}): OfflineQueueSummary {
  return {
    pending: 0,
    paused: 0,
    conflict: 0,
    requiresReview: 0,
    totalOutstanding: 0,
    accepted: 0,
    collections: 1,
    ...overrides,
  };
}

function setup(
  initialState: OfflineCollectionState = makeState(),
  initialQueue: OfflineQueueSummary = makeQueueSummary()
) {
  const state = ref<OfflineCollectionState | null>(initialState);
  const queueSummary = ref<OfflineQueueSummary | null>(initialQueue);
  const activeCollectionId = ref<string | null>("collection-a");
  harness.offline = { state, queueSummary, activeCollectionId };
  return { state, queueSummary, activeCollectionId };
}

describe("useOfflineViewVersion", () => {
  test("ignores status, sync flags, file progress and last outcome changes", async () => {
    const { state, queueSummary } = setup();
    const version = useOfflineViewVersion();
    const refresh = vi.fn();
    useOfflineRefresh(refresh, () => true);

    state.value = makeState({
      status: "syncing",
      syncing: true,
      filesSyncing: true,
      writesSyncing: true,
      downloadedBytes: 512,
      requiredBytes: 4096,
      requiredFileCount: 3,
      committedFileCount: 1,
      downloadingFileId: "file-1",
      failedFileIds: ["file-2"],
      fileSyncError: "interrupted",
      lastOutcome: "unknown",
      capturedAt: "2026-12-22T12:00:00Z",
      confirmedAt: "2026-12-22T12:00:00Z",
    });
    await nextTick();
    expect(version.value).toBe(0);
    expect(refresh).not.toHaveBeenCalled();

    state.value = makeState({ status: "offline", lastOutcome: "session_unverified" });
    await nextTick();
    expect(version.value).toBe(0);
    expect(refresh).not.toHaveBeenCalled();

    state.value = makeState({ status: "online", lastOutcome: "confirmed" });
    queueSummary.value = makeQueueSummary();
    await nextTick();
    expect(version.value).toBe(0);
    expect(refresh).not.toHaveBeenCalled();
  });

  test("bumps on snapshot, availability, queue and active collection changes", async () => {
    const { state, queueSummary, activeCollectionId } = setup();
    const version = useOfflineViewVersion();
    const refresh = vi.fn();
    useOfflineRefresh(refresh, () => true);

    state.value = makeState({ snapshotVersion: "snap-2" });
    await nextTick();
    expect(version.value).toBe(1);
    expect(refresh).toHaveBeenCalledTimes(1);

    state.value = makeState({ snapshotVersion: "snap-2", visibility: "hidden", readAvailable: false });
    await nextTick();
    expect(version.value).toBe(2);

    state.value = makeState({ snapshotVersion: "snap-2", writePrepared: false });
    await nextTick();
    expect(version.value).toBe(3);

    state.value = makeState({
      snapshotVersion: "snap-2",
      writePrepared: false,
      queueCounts: {
        pending: 1,
        paused: 0,
        conflict: 0,
        requiresReview: 0,
        totalOutstanding: 1,
        accepted: 0,
      },
    });
    await nextTick();
    expect(version.value).toBe(4);

    queueSummary.value = makeQueueSummary({ pending: 1, totalOutstanding: 1 });
    await nextTick();
    expect(version.value).toBe(5);

    activeCollectionId.value = "collection-b";
    await nextTick();
    expect(version.value).toBe(6);
    expect(refresh).toHaveBeenCalledTimes(6);
  });

  test("does not refresh when the same state object is replaced with equal data", async () => {
    const { state, queueSummary } = setup();
    const version = useOfflineViewVersion();
    const refresh = vi.fn();
    useOfflineRefresh(refresh, () => true);

    state.value = makeState({ status: "syncing", syncing: true });
    queueSummary.value = makeQueueSummary();
    await nextTick();
    expect(version.value).toBe(0);
    expect(refresh).not.toHaveBeenCalled();
  });
});
