import { ref, type Ref } from "vue";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { EntityOut, EntitySummary, Group } from "~/lib/api/types/data-contracts";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "~/lib/offline/types";
import type { CollectionReadResult } from "~/composables/use-collection-reader";
import { useLabelResolver } from "./use-label-resolver";

const harness = vi.hoisted(() => ({
  reader: null as unknown,
  offline: null as unknown,
  preferences: null as unknown,
  browserOffline: false,
}));

vi.mock("~/composables/use-collection-reader", () => ({
  useCollectionReader: () => harness.reader,
}));
vi.mock("~/composables/use-offline-mode", () => ({
  useOfflineMode: () => harness.offline,
}));
vi.mock("~/composables/use-preferences", () => ({
  useViewPreferences: () => harness.preferences,
}));
vi.mock("~/lib/offline/guard", () => ({
  isBrowserOffline: () => harness.browserOffline,
}));

const ITEM_TYPE = "11111111-1111-4111-8111-111111111111";
const LOCATION_TYPE = "22222222-2222-4222-8222-222222222222";
const ITEM_A = "20000000-0000-4000-8000-000000000001";
const LOCATION_A = "10000000-0000-4000-8000-000000000001";
const ITEM_B = "20000000-0000-4000-8000-000000000010";
const COLLECTION_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const COLLECTION_C = "cccccccc-cccc-4ccc-8ccc-cccccccccccc";
const LEGACY_HTTPS = "https://homebox.tazik.pro";
const LEGACY_HTTP = "http://homebox.local:7745";
const FOREIGN_ORIGIN = "https://evil.example";

interface ReaderMock {
  group: { get: ReturnType<typeof vi.fn> };
  items: { get: ReturnType<typeof vi.fn>; getAll: ReturnType<typeof vi.fn> };
  assets: { get: ReturnType<typeof vi.fn> };
}

interface OfflineState {
  collectionId: string;
  principalActive: boolean;
  saved: boolean;
  status: string;
  readAvailable: boolean;
}

interface OfflineMock {
  activeCollectionId: Ref<string | null>;
  state: Ref<OfflineState | null>;
  isReadOnly: Ref<boolean>;
  getClient: () => OfflineClientMock | null;
}

interface OfflineClientMock {
  getState: ReturnType<typeof vi.fn>;
  getVisibleSnapshot: ReturnType<typeof vi.fn>;
}

function entity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
  return {
    assetId: "",
    description: "",
    notes: "",
    quantity: 1,
    insured: false,
    archived: false,
    createdAt: "2026-01-01T10:00:00Z",
    updatedAt: "2026-02-01T10:00:00Z",
    parentId: null,
    locationId: null,
    entityTypeId: ITEM_TYPE,
    tagIds: [],
    serialNumber: "",
    modelNumber: "",
    manufacturer: "",
    purchaseDate: null,
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: null,
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: false,
    warrantyExpires: null,
    warrantyDetails: "",
    fields: [],
    attachments: [],
    ...overrides,
  };
}

function snapshot(
  collectionId: string,
  name: string,
  legacyLabelOrigins: string[],
  entities: OfflineSnapshotEntity[]
): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: `snap_${collectionId}`,
    collectionId,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: collectionId, name, currency: "RUB", legacyLabelOrigins },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities,
  };
}

const snapshotA = snapshot(
  COLLECTION_A,
  "Дом",
  [LEGACY_HTTPS, LEGACY_HTTP],
  [
    entity({ id: ITEM_A, name: "Cordless drill", assetId: "000-042" }),
    entity({ id: LOCATION_A, name: "Чердак", entityTypeId: LOCATION_TYPE }),
  ]
);
const snapshotB = snapshot(
  COLLECTION_B,
  "Дача",
  ["https://legacy-b.example"],
  [entity({ id: ITEM_B, name: "Cabin kayak", assetId: "000-100" })]
);

function groupResult(origins: string[]): CollectionReadResult<Group> {
  return {
    status: 200,
    error: false,
    data: {
      id: COLLECTION_A,
      name: "Дом",
      currency: "RUB",
      legacyLabelOrigins: origins,
      labelSettings: { showDescription: false, showTags: false, showLocation: true },
      createdAt: "2026-01-01T00:00:00Z",
      updatedAt: "2026-01-01T00:00:00Z",
      role: "owner",
    },
  };
}

function entityOut(id: string, name: string, isLocation = false): EntityOut {
  return {
    id,
    name,
    entityType: {
      id: isLocation ? LOCATION_TYPE : ITEM_TYPE,
      name: isLocation ? "Location" : "Item",
      description: "",
      isLocation,
      icon: "",
      defaultTemplateId: "",
      defaultTemplate: {
        id: "",
        name: "",
        description: "",
        createdAt: "2026-01-01T00:00:00Z",
        updatedAt: "2026-01-01T00:00:00Z",
      },
      createdAt: "2026-01-01T00:00:00Z",
      updatedAt: "2026-01-01T00:00:00Z",
    },
    archived: false,
    assetId: "",
    attachments: [],
    children: [],
    createdAt: "2026-01-01T00:00:00Z",
    description: "",
    fields: [],
    insured: false,
    itemCount: 0,
    lifetimeWarranty: false,
    locationId: null,
    manufacturer: "",
    modelNumber: "",
    notes: "",
    purchaseDate: "0001-01-01T00:00:00Z",
    purchaseFrom: "",
    purchasePrice: 0,
    quantity: 1,
    serialNumber: "",
    soldDate: "0001-01-01T00:00:00Z",
    soldNotes: "",
    soldPrice: 0,
    soldTo: "",
    syncChildEntityLocations: false,
    tags: [],
    totalPrice: 0,
    updatedAt: "2026-02-01T00:00:00Z",
    warrantyDetails: "",
    warrantyExpires: "0001-01-01T00:00:00Z",
  };
}

function childSummary(id: string, name: string): EntitySummary {
  return {
    id,
    name,
    assetId: "",
    archived: false,
    createdAt: "2026-01-01T00:00:00Z",
    description: "",
    itemCount: 0,
    insured: false,
    purchasePrice: 0,
    quantity: 1,
    soldDate: "0001-01-01T00:00:00Z",
    tags: [],
    updatedAt: "2026-02-01T00:00:00Z",
  };
}

let reader: ReaderMock;

function setOnlineReader(origins: string[]): void {
  reader.group.get.mockResolvedValue(groupResult(origins));
  reader.items.get.mockImplementation(async (id: string) => ({
    error: false,
    data: id === LOCATION_A ? entityOut(id, "Чердак", true) : entityOut(id, id === ITEM_A ? "Cordless drill" : id),
  }));
  reader.items.getAll.mockResolvedValue({
    error: false,
    data: { items: [childSummary("20000000-0000-4000-8000-000000000099", "Battery")] },
  });
  reader.assets.get.mockResolvedValue({
    error: false,
    data: { total: 1, items: [childSummary(ITEM_A, "Cordless drill")] },
  });
}

function setupOnline(origins: string[] = [LEGACY_HTTPS, LEGACY_HTTP]): void {
  reader = {
    group: { get: vi.fn() },
    items: { get: vi.fn(), getAll: vi.fn() },
    assets: { get: vi.fn() },
  };
  setOnlineReader(origins);
  harness.reader = reader;
  harness.preferences = ref({ collectionId: COLLECTION_A });
  harness.offline = {
    activeCollectionId: ref(COLLECTION_A),
    state: ref(null),
    isReadOnly: ref(false),
    getClient: () => null,
  } satisfies OfflineMock;
  harness.browserOffline = false;
}

function setupOffline(): void {
  reader = {
    group: { get: vi.fn().mockResolvedValue({ status: 503, error: true, data: null }) },
    items: { get: vi.fn(), getAll: vi.fn() },
    assets: { get: vi.fn() },
  };
  harness.reader = reader;
  harness.preferences = ref({ collectionId: COLLECTION_A });
  const state = ref<OfflineState | null>({
    collectionId: COLLECTION_A,
    principalActive: true,
    saved: true,
    status: "offline",
    readAvailable: true,
  });
  const savedStates = new Map<string, OfflineState>([
    [
      COLLECTION_A,
      { collectionId: COLLECTION_A, principalActive: true, saved: true, status: "offline", readAvailable: true },
    ],
    [
      COLLECTION_B,
      { collectionId: COLLECTION_B, principalActive: true, saved: true, status: "offline", readAvailable: true },
    ],
  ]);
  const snapshots = new Map<string, OfflineSnapshotV1>([
    [COLLECTION_A, snapshotA],
    [COLLECTION_B, snapshotB],
  ]);
  const client: OfflineClientMock = {
    getState: vi.fn(async (collectionId: string) => {
      const found = savedStates.get(collectionId);
      if (found) return found;
      return { collectionId, principalActive: true, saved: false, status: "offline", readAvailable: false };
    }),
    getVisibleSnapshot: vi.fn(async (collectionId: string) => snapshots.get(collectionId) ?? null),
  };
  harness.offline = {
    activeCollectionId: ref(COLLECTION_A),
    state,
    isReadOnly: ref(false),
    getClient: () => client,
  } satisfies OfflineMock;
  harness.browserOffline = true;
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("label resolver legacy label origins", () => {
  test("reads the active collection legacy origins online and opens item, location and asset labels", async () => {
    setupOnline();
    const resolver = useLabelResolver();

    const item = await resolver.resolveQrValue(`${LEGACY_HTTPS}/item/${ITEM_A}`);
    expect(item).toMatchObject({
      type: "entity",
      entityType: "item",
      entityId: ITEM_A,
      path: `/item/${ITEM_A}`,
      collectionId: COLLECTION_A,
      source: "online",
    });
    expect(reader.group.get).toHaveBeenCalled();
    expect(reader.items.get).toHaveBeenCalledWith(ITEM_A);

    const location = await resolver.resolveQrValue(`${LEGACY_HTTPS}/location/${LOCATION_A}`);
    expect(location).toMatchObject({
      type: "entity",
      entityType: "location",
      entityId: LOCATION_A,
      path: `/location/${LOCATION_A}`,
      collectionId: COLLECTION_A,
    });

    const asset = await resolver.resolveQrValue(`${LEGACY_HTTP}/a/000-042`);
    expect(asset).toMatchObject({
      type: "entity",
      entityType: "item",
      entityId: ITEM_A,
      path: `/item/${ITEM_A}`,
      collectionId: COLLECTION_A,
    });
    expect(reader.assets.get).toHaveBeenCalledWith("000-042", 1, 50);
  });

  test("rejects foreign origins and unsupported legacy paths online without loading the record", async () => {
    setupOnline();
    const resolver = useLabelResolver();

    expect(await resolver.resolveQrValue(`${FOREIGN_ORIGIN}/item/${ITEM_A}`)).toEqual({ type: "invalid" });
    expect(await resolver.resolveQrValue(`${LEGACY_HTTPS}/search?q=drill`)).toEqual({ type: "invalid" });
    expect(await resolver.resolveQrValue(`${LEGACY_HTTPS}/item/not-a-uuid`)).toEqual({ type: "invalid" });
    expect(await resolver.resolveQrValue(`http://homebox.tazik.pro/item/${ITEM_A}`)).toEqual({ type: "invalid" });
    expect(reader.items.get).not.toHaveBeenCalled();
    expect(reader.assets.get).not.toHaveBeenCalled();
  });

  test("reads legacy origins from the active offline snapshot and resolves legacy labels locally", async () => {
    setupOffline();
    const resolver = useLabelResolver();

    const item = await resolver.resolveQrValue(`${LEGACY_HTTPS}/item/${ITEM_A}`);
    expect(item).toMatchObject({
      type: "entity",
      entityType: "item",
      entityId: ITEM_A,
      path: `/item/${ITEM_A}`,
      collectionId: COLLECTION_A,
      source: "local",
    });

    const location = await resolver.resolveQrValue(`${LEGACY_HTTP}/location/${LOCATION_A}`);
    expect(location).toMatchObject({
      type: "entity",
      entityType: "location",
      entityId: LOCATION_A,
      source: "local",
    });

    const asset = await resolver.resolveQrValue(`${LEGACY_HTTPS}/a/000-042`);
    expect(asset).toMatchObject({
      type: "entity",
      entityType: "item",
      entityId: ITEM_A,
      source: "local",
    });

    expect(await resolver.resolveQrValue(`${FOREIGN_ORIGIN}/item/${ITEM_A}`)).toEqual({ type: "invalid" });
    expect(await resolver.resolveQrValue(`${LEGACY_HTTPS}/search?q=drill`)).toEqual({ type: "invalid" });
  });

  test("uses an explicitly named saved collection's own origins offline and preserves the query", async () => {
    setupOffline();
    const resolver = useLabelResolver();

    const item = await resolver.resolveQrValue(`https://legacy-b.example/item/${ITEM_B}?collection=${COLLECTION_B}`);
    expect(item).toMatchObject({
      type: "entity",
      entityId: ITEM_B,
      path: `/item/${ITEM_B}?collection=${COLLECTION_B}`,
      collectionId: COLLECTION_B,
      source: "local",
    });

    expect(await resolver.resolveQrValue(`${LEGACY_HTTPS}/item/${ITEM_B}?collection=${COLLECTION_B}`)).toEqual({
      type: "invalid",
    });

    expect(await resolver.resolveQrValue(`${LEGACY_HTTPS}/item/${ITEM_A}?collection=${COLLECTION_C}`)).toEqual({
      type: "unavailable",
      collectionId: COLLECTION_C,
      reason: "explicit_collection_unavailable",
    });
  });
});
