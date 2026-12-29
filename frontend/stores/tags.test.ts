import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { TagOut } from "~~/lib/api/types/data-contracts";
import { useTagStore } from "./tags";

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

const tag = {
  id: "tag-1",
  parentId: "00000000-0000-0000-0000-000000000000",
  name: "Tools",
  description: "",
  color: "",
  icon: "",
} as TagOut;

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(r => {
    resolve = r;
  });
  return { promise, resolve };
}

describe("tag store", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
  });

  test("the tags getter never triggers a network call and distinguishes unloaded from empty", async () => {
    const getAll = vi.fn(async () => ({ status: 200, error: false, data: [] }));
    harness.client = { tags: { getAll } };
    const store = useTagStore();

    expect(store.loaded).toBe(false);
    expect(store.tags).toEqual([]);
    expect(getAll).not.toHaveBeenCalled();

    await store.ensureAllTagsFetched();
    expect(store.loaded).toBe(true);
    expect(store.tags).toEqual([]);
    expect(getAll).toHaveBeenCalledTimes(1);
  });

  test("deduplicates concurrent tag loads and retries after a failed load", async () => {
    const first = deferred<{ status: number; error: boolean; data: TagOut[] }>();
    const getAll = vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce({ status: 500, error: true, data: [] })
      .mockResolvedValueOnce({ status: 200, error: false, data: [tag] });
    harness.client = { tags: { getAll } };
    const store = useTagStore();

    const loadA = store.ensureAllTagsFetched();
    const loadB = store.ensureAllTagsFetched();
    await Promise.resolve();
    expect(getAll).toHaveBeenCalledTimes(1);
    first.resolve({ status: 200, error: false, data: [tag] });
    await Promise.all([loadA, loadB]);
    expect(store.tags).toEqual([tag]);

    store.reset();
    expect(store.loaded).toBe(false);
    const failed = await store.ensureAllTagsFetched();
    expect(failed.error).toBe(true);
    expect(store.loaded).toBe(false);
    expect(getAll).toHaveBeenCalledTimes(2);

    const retried = await store.ensureAllTagsFetched();
    expect(retried.error).toBe(false);
    expect(store.loaded).toBe(true);
    expect(store.tags).toEqual([tag]);
    expect(getAll).toHaveBeenCalledTimes(3);
  });
});
