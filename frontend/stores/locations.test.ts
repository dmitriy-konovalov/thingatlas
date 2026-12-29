import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { EntitySummary } from "~~/lib/api/types/data-contracts";
import { useLocationStore } from "./locations";

const harness = vi.hoisted(() => ({
  client: null as unknown,
}));

vi.stubGlobal("useCollectionReader", () => harness.client);
vi.mock("~/composables/use-collections", () => ({
  useCollections: () => ({ ensureCollectionsReady: async () => undefined }),
}));
vi.mock("~/composables/use-offline-store-sync", () => ({
  bindOfflineStoreRefresh: vi.fn(),
}));

const attic = {
  id: "location-1",
  name: "Attic",
  quantity: 1,
  assetId: "",
  description: "",
  archived: false,
  insured: false,
  itemCount: 1,
  purchasePrice: 0,
  soldDate: "",
  tags: [],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
} as EntitySummary;

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(r => {
    resolve = r;
  });
  return { promise, resolve };
}

describe("location store", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
  });

  test("getters are pure and do not start location requests", () => {
    const getLocations = vi.fn();
    harness.client = { items: { getLocations, getTree: vi.fn() } };
    const store = useLocationStore();

    expect(store.parentLocations).toEqual([]);
    expect(store.parentsLoaded).toBe(false);
    expect(store.allLocations).toEqual([]);
    expect(store.locationsLoaded).toBe(false);
    expect(getLocations).not.toHaveBeenCalled();
  });

  test("deduplicates concurrent parent loads and allows a retry after failure", async () => {
    const first = deferred<{ status: number; error: boolean; data: EntitySummary[] }>();
    const getLocations = vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce({ status: 500, error: true, data: [] })
      .mockResolvedValueOnce({ status: 200, error: false, data: [attic] });
    harness.client = { items: { getLocations, getTree: vi.fn() } };
    const store = useLocationStore();

    const loadA = store.ensureParentsFetched();
    const loadB = store.ensureParentsFetched();
    await Promise.resolve();
    expect(getLocations).toHaveBeenCalledTimes(1);
    expect(getLocations).toHaveBeenCalledWith({ filterChildren: true });
    first.resolve({ status: 200, error: false, data: [attic] });
    await Promise.all([loadA, loadB]);
    expect(store.parentsLoaded).toBe(true);
    expect(store.parentLocations).toEqual([attic]);

    store.reset();
    expect(store.parentsLoaded).toBe(false);
    const failed = await store.ensureParentsFetched();
    expect(failed.error).toBe(true);
    expect(store.parentsLoaded).toBe(false);
    expect(getLocations).toHaveBeenCalledTimes(2);

    const retried = await store.ensureParentsFetched();
    expect(retried.error).toBe(false);
    expect(store.parentsLoaded).toBe(true);
    expect(store.parentLocations).toEqual([attic]);
    expect(getLocations).toHaveBeenCalledTimes(3);
  });

  test("deduplicates concurrent child location loads", async () => {
    const getLocations = vi.fn(async () => ({ status: 200, error: false, data: [attic] }));
    harness.client = { items: { getLocations, getTree: vi.fn() } };
    const store = useLocationStore();

    await Promise.all([store.ensureLocationsFetched(), store.ensureLocationsFetched()]);
    expect(getLocations).toHaveBeenCalledTimes(1);
    expect(getLocations).toHaveBeenCalledWith({ filterChildren: false });
    expect(store.locationsLoaded).toBe(true);
    expect(store.allLocations).toEqual([attic]);
  });
});
