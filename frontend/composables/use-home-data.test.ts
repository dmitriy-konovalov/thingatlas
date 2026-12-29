import type { EntityListResult, EntitySummary, Group, GroupStatistics, TagOut } from "~~/lib/api/types/data-contracts";
import { describe, expect, test, vi } from "vitest";

import { fetchHomeSnapshot, type HomeSnapshotSources } from "./use-home-data";
import { statCardData } from "~/pages/home/statistics";
import { itemsTable } from "~/pages/home/table";

vi.mock("~/composables/use-collection-reader", () => ({
  useCollectionReader: () => ({}),
}));
vi.mock("~/composables/use-collections", () => ({
  useCollections: () => ({ ensureCollectionsReady: async () => undefined }),
}));
vi.mock("~/composables/use-formatters", () => ({
  setCurrency: vi.fn(),
}));
vi.mock("~/stores/locations", () => ({
  useLocationStore: () => ({}),
}));
vi.mock("~/stores/tags", () => ({
  useTagStore: () => ({}),
}));

const group = {
  id: "collection-a",
  name: "Home",
  currency: "RUB",
  role: "owner",
  legacyLabelOrigins: [],
  labelSettings: { showDescription: false, showLocation: true, showTags: false },
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
} as Group;

const stats = {
  totalItemPrice: 1234.5,
  totalItems: 2,
  totalLocations: 1,
  totalTags: 3,
  totalUsers: 1,
  totalWithWarranty: 0,
} as GroupStatistics;

const item = {
  id: "item-1",
  name: "Cordless drill",
  quantity: 1,
  assetId: "000-042",
  description: "",
  archived: false,
  insured: false,
  itemCount: 0,
  purchasePrice: 1234.5,
  soldDate: "",
  tags: [],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
} as EntitySummary;

const location = {
  ...item,
  id: "location-1",
  name: "Attic",
  itemCount: 1,
} as EntitySummary;

const tag = {
  id: "tag-1",
  parentId: "00000000-0000-0000-0000-000000000000",
  name: "Tools",
  description: "",
  color: "",
  icon: "",
} as TagOut;

function ok<T>(data: T) {
  return { status: 200, error: false, data };
}

function sources(overrides: Partial<HomeSnapshotSources> = {}) {
  return {
    group: vi.fn(async () => ok(group)),
    stats: vi.fn(async () => ok(stats)),
    recentItems: vi.fn(async () =>
      ok({
        items: [item],
        page: 1,
        pageSize: 5,
        total: 1,
        totalPrice: 1234.5,
      } as EntityListResult)
    ),
    locations: vi.fn(async () => [location]),
    tags: vi.fn(async () => [tag]),
    ...overrides,
  } satisfies HomeSnapshotSources;
}

describe("fetchHomeSnapshot", () => {
  test("returns one typed snapshot containing every source", async () => {
    const input = sources();
    const snapshot = await fetchHomeSnapshot(input);

    expect(snapshot).toEqual({
      collectionId: "collection-a",
      currency: "RUB",
      stats,
      recentItems: [item],
      locations: [location],
      tags: [tag],
    });
    expect(input.group).toHaveBeenCalledTimes(1);
    expect(input.stats).toHaveBeenCalledTimes(1);
    expect(input.recentItems).toHaveBeenCalledTimes(1);
    expect(input.locations).toHaveBeenCalledTimes(1);
    expect(input.tags).toHaveBeenCalledTimes(1);
  });

  test("requests all sources in parallel", async () => {
    const started: string[] = [];
    let release!: () => void;
    const gate = new Promise<void>(resolve => {
      release = resolve;
    });
    const tracked = <T>(name: string, value: T) =>
      vi.fn(async (): Promise<T> => {
        started.push(name);
        await gate;
        return value;
      });

    const promise = fetchHomeSnapshot({
      group: tracked("group", ok(group)),
      stats: tracked("stats", ok(stats)),
      recentItems: tracked("recentItems", ok({ items: [], total: 0, page: 1, pageSize: 5, totalPrice: 0 })),
      locations: tracked("locations", []),
      tags: tracked("tags", []),
    });

    await Promise.resolve();
    expect(started.sort()).toEqual(["group", "locations", "recentItems", "stats", "tags"]);
    release();
    await expect(promise).resolves.toMatchObject({ recentItems: [], locations: [], tags: [] });
  });

  test("rejects the whole snapshot when any read fails", async () => {
    await expect(
      fetchHomeSnapshot(
        sources({
          stats: vi.fn(async () => ({ status: 500, error: true, data: stats })),
        })
      )
    ).rejects.toThrow(/statistics/i);

    await expect(
      fetchHomeSnapshot(
        sources({
          locations: vi.fn(async () => null),
        })
      )
    ).rejects.toThrow(/locations/i);

    await expect(
      fetchHomeSnapshot(
        sources({
          tags: vi.fn(async () => null),
        })
      )
    ).rejects.toThrow(/tags/i);
  });
});

describe("home mappers", () => {
  test("statCardData maps ready statistics without loading defaults", () => {
    expect(
      statCardData(stats, {
        totalValue: "Value",
        totalItems: "Items",
        totalLocations: "Locations",
        totalTags: "Tags",
      })
    ).toEqual([
      { label: "Value", value: 1234.5, type: "currency" },
      { label: "Items", value: 2, type: "number" },
      { label: "Locations", value: 1, type: "number" },
      { label: "Tags", value: 3, type: "number" },
    ]);
  });

  test("itemsTable exposes the ready recent items", () => {
    expect(itemsTable({ recentItems: [item] })).toEqual({ items: [item] });
  });
});
