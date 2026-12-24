import { faker } from "@faker-js/faker";
import { describe, expect, test } from "vitest";
import { PublicApi } from "../api/public";
import { UserClient } from "../api/user";
import type { EntityCreate, EntityOut, EntityPatch, TagCreate } from "../api/types/data-contracts";
import type { ItemsQuery as ClientItemsQuery } from "../api/classes/items";
import { Requests } from "../requests";
import { overrideParts } from "../api/base/urls";
import * as config from "../../test/config";
import { AttachmentTypes } from "../api/types/non-generated";
import { createOfflineCollectionReader } from "./collection-reader";
import type { OfflineItemQuery } from "./search";
import { validateSnapshot } from "./snapshot-validation";
import type { OfflineSnapshotV1 } from "./types";

async function createUserClient(): Promise<{ api: UserClient; token: string; groupId: string }> {
  overrideParts(config.BASE_URL, "/api/v1");
  const publicApi = new PublicApi(new Requests(""));
  const registration = {
    email: faker.internet.email(),
    password: `P@ss-${faker.string.alphanumeric(16)}`,
    name: faker.person.fullName(),
  };
  const registerResponse = await publicApi.register({ ...registration, token: "" });
  expect([200, 204]).toContain(registerResponse.status);
  const loginResponse = await publicApi.login(registration.email, registration.password);
  expect(loginResponse.status, await JSON.stringify(loginResponse.data)).toBe(200);
  const token = loginResponse.data.token;
  const attachmentToken = loginResponse.data.attachmentToken;
  const bootstrapApi = new UserClient(new Requests("", token), attachmentToken);
  const createdGroup = await bootstrapApi.group.create(`Offline parity ${faker.string.alphanumeric(8)}`);
  expect(createdGroup.response.status, JSON.stringify(createdGroup.data)).toBe(201);
  const groupId = createdGroup.data.id;
  const api = new UserClient(new Requests("", token, { "X-Tenant": groupId }), attachmentToken);
  return { api, token, groupId };
}

function createPayload(name: string, itemTypeId: string, extra: Partial<EntityCreate> = {}): EntityCreate {
  return {
    name,
    description: "",
    entityTypeId: itemTypeId,
    quantity: 1,
    tagIds: [],
    ...extra,
  };
}

async function createEntity(api: UserClient, payload: EntityCreate): Promise<EntityOut> {
  const response = await api.items.create(payload);
  expect(response.response.status, JSON.stringify(response.data)).toBe(201);
  return response.data;
}

async function patchEntity(api: UserClient, id: string, patch: Partial<EntityPatch>): Promise<EntityOut> {
  const response = await api.items.patch(id, { id, ...patch });
  expect(response.response.status, JSON.stringify(response.data)).toBe(200);
  return response.data;
}

async function createTag(api: UserClient, payload: TagCreate) {
  const response = await api.tags.create(payload);
  expect(response.response.status, JSON.stringify(response.data)).toBe(201);
  return response.data;
}

const ONE_PIXEL_PNG = Uint8Array.from(
  atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="),
  char => char.charCodeAt(0)
);

describe("offline local search parity with the server database engine", () => {
  test("shared datasets and queries produce identical entities, order and pagination", async () => {
    const { api, token, groupId } = await createUserClient();

    const entityTypes = await api.entityTypes.getAll();
    expect(entityTypes.response.status).toBe(200);
    const locationType = entityTypes.data.find(type => type.isLocation);
    const itemType = entityTypes.data.find(type => !type.isLocation);
    expect(locationType).toBeTruthy();
    expect(itemType).toBeTruthy();

    const tools = await createTag(api, {
      name: "Tools-parity",
      description: "",
      color: "",
      icon: "",
    });
    const cordless = await createTag(api, {
      name: "Cordless-parity",
      description: "",
      color: "",
      icon: "",
      parentId: tools.id,
    });
    const electronics = await createTag(api, {
      name: "Electronics-parity",
      description: "",
      color: "",
      icon: "",
    });
    const batteryTag = await createTag(api, {
      name: "Battery-parity",
      description: "",
      color: "",
      icon: "",
      parentId: electronics.id,
    });

    const attic = await createEntity(api, createPayload("Attic", locationType!.id, { parentId: null }));
    const shelf = await createEntity(api, createPayload("Shelf", locationType!.id, { parentId: attic.id }));
    await createEntity(api, createPayload("Garage", locationType!.id, { parentId: null }));

    const drill = await createEntity(
      api,
      createPayload("Cordless drill", itemType!.id, { parentId: attic.id, tagIds: [cordless.id] })
    );
    const box = await createEntity(
      api,
      createPayload("Red Tool Box", itemType!.id, { parentId: shelf.id, tagIds: [tools.id] })
    );
    const bit = await createEntity(
      api,
      createPayload("Drill bit", itemType!.id, {
        parentId: attic.id,
        tagIds: [electronics.id],
        description: "Café Électrónica 100% cotton Бита для шуруповёрта",
      })
    );
    const battery = await createEntity(
      api,
      createPayload("Battery pack", itemType!.id, {
        parentId: drill.id,
        tagIds: [tools.id, cordless.id, batteryTag.id],
      })
    );
    const spare = await createEntity(
      api,
      createPayload("Spare part", itemType!.id, {
        parentId: drill.id,
        locationId: shelf.id,
        tagIds: [electronics.id],
      })
    );
    const orphan = await createEntity(
      api,
      createPayload("Orphan item", itemType!.id, { tagIds: [tools.id, electronics.id] })
    );
    await patchEntity(api, orphan.id, { description: "a_b pattern" });
    const archived = await createEntity(api, createPayload("Old archived box", itemType!.id, {}));

    await patchEntity(api, drill.id, {
      assetId: "000-042",
      serialNumber: "SN-998877",
      modelNumber: "MX-1000",
      manufacturer: "Acme Corp",
      notes: "stored in the attic",
      purchaseFrom: "Conrad Electronic",
      quantity: 5,
      purchasePrice: 199.99,
      insured: true,
    });
    await patchEntity(api, box.id, {
      assetId: "000-007",
      quantity: 2,
      purchasePrice: 50,
      fields: { set: [{ name: "Condition", type: "text", textValue: "Clean" }], remove: [] },
    });
    await patchEntity(api, bit.id, {
      assetId: "000-003",
      quantity: 3,
      purchasePrice: 20,
      fields: { set: [{ name: "Condition", type: "text", textValue: "Dirty" }], remove: [] },
    });
    await patchEntity(api, battery.id, {
      assetId: "000-004",
      quantity: 1,
      purchasePrice: 10,
      insured: true,
    });
    await patchEntity(api, spare.id, { assetId: "000-005", quantity: 4, purchasePrice: 30 });
    await patchEntity(api, orphan.id, { assetId: "000-006", quantity: 6, purchasePrice: 40 });
    await patchEntity(api, archived.id, {
      assetId: "000-008",
      quantity: 7,
      purchasePrice: 60,
      archived: true,
    });
    await patchEntity(api, drill.id, {
      fields: { set: [{ name: "Voltage", type: "text", textValue: "18 V" }], remove: [] },
    });

    const photoResponse = await api.items.attachments.add(
      bit.id,
      new Blob([ONE_PIXEL_PNG], { type: "image/png" }),
      "bit.png",
      AttachmentTypes.Photo,
      true
    );
    expect(photoResponse.response.status, JSON.stringify(photoResponse.data)).toBe(201);

    const snapshotResponse = await fetch(`${config.BASE_URL}/api/v1/offline/collections/${groupId}/snapshot`, {
      headers: { Authorization: token },
      cache: "no-store",
    });
    expect(snapshotResponse.status, await snapshotResponse.clone().text()).toBe(200);
    const snapshot = validateSnapshot(await snapshotResponse.json(), groupId) as OfflineSnapshotV1;
    expect(snapshot.collection.legacyLabelOrigins).toEqual([]);
    const reader = createOfflineCollectionReader(snapshot);

    const accentProbe = await api.items.getAll({ q: "cafe" } as ClientItemsQuery);
    const serverFoldsAccents = accentProbe.data.items.some(item => item.id === bit.id);

    const allQueries: Array<{ name: string; query: OfflineItemQuery }> = [
      { name: "default items", query: {} },
      { name: "search name token", query: { q: "cordless" } },
      { name: "search multi field tokens", query: { q: "acme attic" } },
      { name: "search quoted phrase", query: { q: '"tool box"' } },
      { name: "search cyrillic lowercase", query: { q: "бита" } },
      { name: "search cyrillic uppercase", query: { q: "БИТА" } },
      { name: "search accent", query: { q: "cafe" } },
      { name: "search accented query", query: { q: "electrónica" } },
      { name: "search literal wildcard", query: { q: "100%" } },
      { name: "search literal underscore", query: { q: "a_b" } },
      { name: "search tag name", query: { q: "battery-parity" } },
      { name: "search custom field value", query: { q: "18 v" } },
      { name: "asset lookup dashed", query: { q: "#000-042" } },
      { name: "asset lookup plain", query: { q: "#000042" } },
      { name: "empty result", query: { q: "no-such-entity-anywhere" } },
      { name: "tag any", query: { tags: [tools.id] } },
      { name: "tag parent includes child", query: { tags: [tools.id], matchAllTags: true } },
      { name: "tag all", query: { tags: [tools.id, electronics.id], matchAllTags: true } },
      { name: "tag negation", query: { tags: [tools.id], negateTags: true } },
      { name: "archive included", query: { includeArchived: true } },
      { name: "active only", query: { includeArchived: false } },
      {
        name: "archived only",
        query: { archiveMode: "archived" },
      },
      { name: "effective location attic", query: { parentIds: [attic.id] } },
      { name: "effective location shelf", query: { parentIds: [shelf.id] } },
      { name: "direct parent attic", query: { directParentIds: [attic.id] } },
      { name: "location subtree attic", query: { locationSubtreeIds: [attic.id] } },
      {
        name: "all entity types",
        query: { entityTypeIds: [itemType!.id, locationType!.id], page: -1, pageSize: -1 },
      },
      { name: "locations root", query: { isLocation: true, filterChildren: true } },
      { name: "locations all", query: { entityTypeIds: [locationType!.id], page: -1, pageSize: -1 } },
      { name: "exact field filter", query: { fields: ["Condition=Clean"] } },
      { name: "field filter case sensitive", query: { fields: ["Condition=clean"] } },
      { name: "only with photo metadata", query: { onlyWithPhoto: true } },
      { name: "only without photo", query: { onlyWithoutPhoto: true } },
      {
        name: "composite filters",
        query: {
          q: "бита",
          tags: [electronics.id],
          parentIds: [attic.id],
          includeArchived: false,
          entityTypeIds: [itemType!.id],
        },
      },
      {
        name: "empty composite",
        query: { tags: [tools.id], parentIds: [attic.id], q: "no-match" },
      },
      { name: "sort name asc", query: { orderBy: "name", orderDirection: "asc" } },
      { name: "sort name desc", query: { orderBy: "name", orderDirection: "desc" } },
      { name: "sort createdAt default", query: { orderBy: "createdAt" } },
      { name: "sort createdAt asc", query: { orderBy: "createdAt", orderDirection: "asc" } },
      { name: "sort updatedAt desc", query: { orderBy: "updatedAt", orderDirection: "desc" } },
      { name: "sort assetId asc", query: { orderBy: "assetId", orderDirection: "asc" } },
      { name: "sort quantity desc", query: { orderBy: "quantity", orderDirection: "desc" } },
      { name: "sort purchasePrice desc", query: { orderBy: "purchasePrice", orderDirection: "desc" } },
      { name: "sort location asc", query: { orderBy: "location", orderDirection: "asc" } },
      { name: "sort location desc", query: { orderBy: "location", orderDirection: "desc" } },
      {
        name: "sort insured",
        query: { parentIds: [drill.id], orderBy: "insured", orderDirection: "desc" },
      },
      { name: "page 1", query: { orderBy: "name", page: 1, pageSize: 2 } },
      { name: "page 2", query: { orderBy: "name", page: 2, pageSize: 2 } },
      { name: "page past end", query: { orderBy: "name", page: 9, pageSize: 2 } },
      { name: "empty collection query", query: { entityTypeIds: [locationType!.id], q: "Бита" } },
    ];

    const queries = allQueries.filter(entry => serverFoldsAccents || entry.name !== "search accent");

    for (const { name, query } of queries) {
      const serverResponse = await api.items.getAll(query as ClientItemsQuery);
      expect(serverResponse.error, `${name}: ${JSON.stringify(serverResponse.data)}`).toBe(false);
      const localResult = reader.listEntities(query);
      expect(
        localResult.items.map(item => item.name),
        `${name} names`
      ).toEqual(serverResponse.data.items.map(item => item.name));
      expect(
        localResult.items.map(item => item.id),
        `${name} ids`
      ).toEqual(serverResponse.data.items.map(item => item.id));
      expect(localResult.total, `${name} total`).toBe(serverResponse.data.total);
      expect(localResult.page, `${name} page`).toBe(serverResponse.data.page);
      expect(localResult.pageSize, `${name} pageSize`).toBe(serverResponse.data.pageSize);
      expect(localResult.totalPrice, `${name} totalPrice`).toBeCloseTo(serverResponse.data.totalPrice, 6);
    }

    // Tree parity, including nested items and the explicit location override.
    const serverTree = await api.items.getTree({ withItems: true });
    expect(serverTree.response.status).toBe(200);
    expect(reader.getTree({ withItems: true }), "tree").toEqual(serverTree.data);

    // Card and derived fields parity for an unviewed entity.
    const serverDrill = await api.items.get(drill.id);
    expect(serverDrill.response.status).toBe(200);
    const localDrill = reader.getEntity(drill.id)!;
    expect(localDrill.name).toBe(serverDrill.data.name);
    expect(localDrill.parent?.id).toBe(serverDrill.data.parent?.id);
    expect(localDrill.location?.id).toBe(serverDrill.data.location?.id);
    expect(localDrill.tags.map(tag => tag.id)).toEqual(serverDrill.data.tags.map(tag => tag.id));
    expect(localDrill.fields.map(field => [field.name, field.textValue])).toEqual(
      serverDrill.data.fields.map(field => [field.name, field.textValue])
    );
    expect(reader.fullpath(spare.id).map(part => part.id)).toEqual(
      (await api.items.fullpath(spare.id)).data.map(part => part.id)
    );

    // Location page parity including override placement and child counts.
    const serverShelf = await api.items.get(shelf.id);
    expect(serverShelf.response.status).toBe(200);
    const localShelf = reader.getEntity(shelf.id)!;
    expect(localShelf.parent?.id).toBe(serverShelf.data.parent?.id);
    expect(reader.listEntities({ parentIds: [shelf.id], page: -1, pageSize: -1 }).items.map(item => item.id)).toEqual(
      (await api.items.getAll({ parentIds: [shelf.id] })).data.items.map(item => item.id)
    );
    const serverLocations = await api.items.getAll({ isLocation: true } as unknown as ClientItemsQuery);
    const localLocations = reader.listEntities({ isLocation: true, page: -1, pageSize: -1 });
    expect(localLocations.items.map(item => [item.id, item.itemCount])).toEqual(
      serverLocations.data.items.map(item => [item.id, item.itemCount ?? 0])
    );

    // Tag and field facets read from the snapshot.
    const serverTags = await api.tags.getAll();
    expect(serverTags.response.status).toBe(200);
    const localTags = reader.getTags();
    expect(new Set(localTags.map(tag => tag.id))).toEqual(new Set(serverTags.data.map(tag => tag.id)));
    expect(new Set(reader.getCustomFieldNames())).toEqual(new Set((await api.items.fields.getAll()).data));
    expect(new Set(reader.getCustomFieldValues("Condition"))).toEqual(
      new Set((await api.items.fields.getAllValues("Condition")).data)
    );

    // Assets lookup matches the server endpoint for an old /a/{assetId} label.
    const serverAsset = await api.assets.get("000-042");
    expect(serverAsset.response.status).toBe(200);
    expect(reader.getAsset("000-042").items.map(item => item.id)).toEqual(serverAsset.data.items.map(item => item.id));
  });
});
