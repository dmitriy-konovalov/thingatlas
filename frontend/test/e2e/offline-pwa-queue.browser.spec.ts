import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-9bbb-bbbbbbbbbbbb";
const ENTITY_ID = examples.ids.itemDrill!;
const TYPE_ID = examples.ids.typeItem!;
const LOCATION_ATTIC = examples.ids.locationAttic!;
const ATTACHMENT_ID = examples.ids.fileOfflineNote!;
const NEW_ENTITY_ID = examples.ids.newEntityKeys!;
const MISSING_ENTITY_ID = "99999999-9999-4999-8999-999999999999";
const OLD_MEMBERSHIP = examples.snapshot.write!.membershipId;
const OLD_EPOCH = examples.snapshot.write!.instanceEpoch;
const NEW_MEMBERSHIP = "mem_01JQ8Z6N2R7Q2K8R5T1V3X9NEW";
const NEW_EPOCH = "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9NEW";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

const user = {
  id: USER_A,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A, COLLECTION_B],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

const baseStatus = {
  health: true,
  versions: [],
  title: "ThingAtlas",
  message: "",
  build: { version: "test", commit: "test", buildTime: "" },
  latest: { version: "test", date: "" },
  demo: false,
  allowRegistration: true,
  cloud: false,
  labelPrinting: false,
  oidc: { enabled: false, allowLocal: true },
  telemetry: { enabled: false },
};

function makePreparedSnapshot(
  collectionId: string,
  name: string,
  options: { snapshotVersion?: string; membershipId?: string; instanceEpoch?: string; entityName?: string } = {}
): OfflineSnapshotV1 {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.collectionId = collectionId;
  snapshot.collection.id = collectionId;
  snapshot.collection.name = name;
  snapshot.snapshotVersion = options.snapshotVersion ?? `snap_${collectionId.slice(0, 4)}_1`;
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  snapshot.write = {
    contractVersion: 1,
    stateRevision: 42,
    instanceEpoch: options.instanceEpoch ?? OLD_EPOCH,
    membershipId: options.membershipId ?? OLD_MEMBERSHIP,
  };
  if (options.entityName) {
    snapshot.entities.find(entity => entity.id === ENTITY_ID)!.name = options.entityName;
  }
  return snapshot;
}

function updateIntent(entityId: string, set: Record<string, unknown>, expected: Record<string, unknown>) {
  return {
    entityId,
    scalars: { set, expected },
  };
}

function updateEffect(entityId: string, set: Record<string, unknown>) {
  return { kind: "entity.update", entityId, set };
}

function makeOperation(
  snapshot: OfflineSnapshotV1,
  collectionId: string,
  overrides: Record<string, unknown> & { commandId: string; sequence: number }
): Record<string, unknown> {
  const write = snapshot.write!;
  const base: Record<string, unknown> = {
    operationVersion: 1,
    commandId: overrides.commandId,
    batchId: null,
    membershipId: write.membershipId,
    instanceEpoch: write.instanceEpoch,
    type: "entity.update",
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: "entity.update" },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
  };
  return Object.assign(base, overrides);
}

function conflictOperation(
  snapshot: OfflineSnapshotV1,
  collectionId: string,
  options: {
    commandId: string;
    sequence: number;
    field: string;
    local: unknown;
    expected: unknown;
    server: unknown;
    entityOverrides?: Record<string, unknown>;
  }
): Record<string, unknown> {
  const baseEntity = snapshot.entities.find(entity => entity.id === ENTITY_ID)!;
  const currentEntity = {
    ...baseEntity,
    ...(options.field === "name" ? { name: options.server } : {}),
    ...(options.field === "notes" ? { notes: options.server } : {}),
    ...options.entityOverrides,
  };
  return makeOperation(snapshot, collectionId, {
    commandId: options.commandId,
    sequence: options.sequence,
    status: "conflict",
    type: "entity.update",
    intent: updateIntent(ENTITY_ID, { [options.field]: options.local }, { [options.field]: options.expected }),
    localEffect: updateEffect(ENTITY_ID, { [options.field]: options.local }),
    lastError: { code: "precondition_conflict", reason: "field_mismatch" },
    result: {
      contractVersion: 1,
      commandId: options.commandId,
      status: "conflict",
      code: "precondition_conflict",
      reason: "field_mismatch",
      stateRevision: 43,
      conflicts: [
        {
          recordType: "entity",
          recordId: ENTITY_ID,
          field: options.field,
          expected: options.expected,
          current: options.server,
          currentVersion: currentEntity.version,
        },
      ],
      current: { entities: [currentEntity] },
    },
  });
}

function uncertainCreateOperation(
  snapshot: OfflineSnapshotV1,
  collectionId: string,
  commandId: string,
  sequence: number
) {
  const localEntity = {
    ...snapshot.entities.find(entity => entity.id === ENTITY_ID)!,
    id: NEW_ENTITY_ID,
    name: "Mystery box",
    assetId: "",
    attachments: [],
    fields: [],
    tagIds: [],
  };
  delete (localEntity as { version?: string }).version;
  const createCommand = examples.commands.entityCreate as unknown as { payload: Record<string, unknown> };
  return makeOperation(snapshot, collectionId, {
    commandId,
    sequence,
    status: "requires_review",
    type: "entity.create",
    intent: structuredClone(createCommand.payload),
    localEffect: { kind: "entity.create", entity: localEntity },
    lastError: { code: "replay_window_closed", reason: "outcome_unknown" },
    result: {
      contractVersion: 1,
      commandId,
      status: "outcome_unknown",
      code: "replay_window_closed",
    },
  });
}

interface SeedCollection {
  snapshot: OfflineSnapshotV1;
  operations?: Array<Record<string, unknown>>;
  outgoingFiles?: Array<{ fileId: string; commandId: string; content: string; mimeType?: string }>;
  committedFiles?: Array<{ fileId: string; content: string; mimeType?: string }>;
}

interface SeedOptions {
  collections: SeedCollection[];
  selectedCollectionId: string;
}

async function seedOffline(page: Page, options: SeedOptions): Promise<void> {
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      user,
      collections,
      selectedCollectionId,
      preferencesKey,
      sessionCacheKey,
    }) => {
      const request = indexedDB.open(databaseName, 2);
      request.onupgradeneeded = () => {
        const database = request.result;
        if (!database.objectStoreNames.contains("principals")) {
          database.createObjectStore("principals", { keyPath: "instanceId" });
        }
        if (!database.objectStoreNames.contains("versions")) {
          database.createObjectStore("versions", { keyPath: ["instanceId", "principalId", "collectionId"] });
        }
        if (!database.objectStoreNames.contains("copies")) {
          database.createObjectStore("copies", { keyPath: ["instanceId", "principalId", "collectionId"] });
        }
        if (!database.objectStoreNames.contains("files")) {
          database.createObjectStore("files", { keyPath: ["instanceId", "principalId", "collectionId", "fileId"] });
        }
        if (!database.objectStoreNames.contains("staging")) {
          database.createObjectStore("staging", {
            keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
          });
        }
        if (!database.objectStoreNames.contains("queue")) {
          database.createObjectStore("queue", { keyPath: ["instanceId", "principalId", "collectionId", "commandId"] });
        }
        if (!database.objectStoreNames.contains("overlays")) {
          database.createObjectStore("overlays", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
          });
        }
        if (!database.objectStoreNames.contains("confirmedResults")) {
          database.createObjectStore("confirmedResults", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
          });
        }
        if (!database.objectStoreNames.contains("outgoingFiles")) {
          database.createObjectStore("outgoingFiles", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId", "fileId"],
          });
        }
        if (!database.objectStoreNames.contains("leases")) {
          database.createObjectStore("leases", { keyPath: ["instanceId", "principalId", "collectionId", "key"] });
        }
      };
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      await new Promise<void>((resolve, reject) => {
        const tx = db.transaction(
          ["principals", "versions", "copies", "files", "queue", "overlays", "outgoingFiles"],
          "readwrite"
        );
        tx.objectStore("principals").put({ instanceId, principalId, generation: 1 });
        const typedCollections = collections as SeedCollection[];
        for (const collection of typedCollections) {
          const { snapshot, operations = [], outgoingFiles = [], committedFiles = [] } = collection;
          const collectionId = snapshot.collectionId;
          tx.objectStore("copies").put({
            instanceId,
            principalId,
            collectionId,
            schemaVersion: 1,
            snapshot,
            snapshotVersion: snapshot.snapshotVersion,
            capturedAt: snapshot.capturedAt,
            visibility: "visible",
            hiddenReason: null,
            selection: { originalTypes: [], originalIds: [] },
            lastConfirmedAt: "2026-12-21T12:00:00Z",
            updatedAt: "2026-12-21T12:00:00Z",
          });
          const maxSequence = operations.reduce((max, operation) => Math.max(max, Number(operation.sequence ?? 0)), 0);
          tx.objectStore("versions").put({
            instanceId,
            principalId,
            collectionId,
            revision: 1,
            sequence: 1,
            operationSequence: maxSequence,
          });
          for (const operation of operations as Array<Record<string, unknown>>) {
            const record: Record<string, unknown> = {
              ...operation,
              operationVersion: 1,
              batchId: operation.batchId ?? null,
              scope: { instanceId, principalId, collectionId },
              dependsOn: operation.dependsOn ?? [],
              resolvedWire: operation.resolvedWire ?? null,
              outgoingFileIds: operation.outgoingFileIds ?? [],
              inflight: operation.inflight ?? null,
              lastError: operation.lastError ?? null,
              result: operation.result ?? null,
              instanceId,
              principalId,
              collectionId,
            };
            tx.objectStore("queue").put(record);
            tx.objectStore("overlays").put({
              instanceId,
              principalId,
              collectionId,
              commandId: record.commandId,
              operationVersion: 1,
              scope: { instanceId, principalId, collectionId },
              sequence: record.sequence,
              membershipId: record.membershipId,
              instanceEpoch: record.instanceEpoch,
              effect: record.localEffect,
            });
          }
          for (const file of outgoingFiles) {
            tx.objectStore("outgoingFiles").put({
              instanceId,
              principalId,
              collectionId,
              fileId: file.fileId,
              schemaVersion: 1,
              commandId: file.commandId,
              blob: new Blob([file.content], { type: file.mimeType ?? "text/plain" }),
              mimeType: file.mimeType ?? "text/plain",
              sizeBytes: new TextEncoder().encode(file.content).length,
              kind: "original",
              title: file.fileId,
            });
          }
          for (const file of committedFiles) {
            tx.objectStore("files").put({
              instanceId,
              principalId,
              collectionId,
              fileId: file.fileId,
              schemaVersion: 1,
              blob: new Blob([file.content], { type: file.mimeType ?? "image/jpeg" }),
              mimeType: file.mimeType ?? "image/jpeg",
              sizeBytes: new TextEncoder().encode(file.content).length,
              kind: "original",
              snapshotVersion: snapshot.snapshotVersion,
              committedAt: "2026-12-21T12:00:00Z",
            });
          }
        }
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
      db.close();

      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId: selectedCollectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId: new URL(page.url()).origin,
      principalId: USER_A,
      user: { ...user, id: USER_A },
      collections: options.collections,
      selectedCollectionId: options.selectedCollectionId,
      preferencesKey,
      sessionCacheKey,
    }
  );
}

type SnapshotResponder = (collectionId: string, route: Route, api: MockApi) => Promise<boolean>;
type CommandResponder = (
  collectionId: string,
  envelope: Record<string, unknown>,
  route: Route,
  api: MockApi
) => Promise<boolean>;

interface MockApi {
  snapshots: Map<string, OfflineSnapshotV1>;
  commands: Array<{ collectionId: string; envelope: Record<string, unknown> }>;
  snapshotRequests: string[];
  setSnapshot(collectionId: string, snapshot: OfflineSnapshotV1): void;
}

async function mockQueueApi(
  page: Page,
  options: {
    snapshots: OfflineSnapshotV1[];
    onSnapshot?: SnapshotResponder;
    onCommand?: CommandResponder;
  }
): Promise<MockApi> {
  const api: MockApi = {
    snapshots: new Map(options.snapshots.map(snapshot => [snapshot.collectionId, snapshot])),
    commands: [],
    snapshotRequests: [],
    setSnapshot(collectionId, snapshot) {
      api.snapshots.set(collectionId, snapshot);
    },
  };
  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (path === "/api/v1/status") {
      await route.fulfill({ json: baseStatus });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({ json: { item: { ...user, id: USER_A } } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (path === "/api/v1/users/logout" || path === "/api/v1/users/logout/all") {
      await route.fulfill({ status: 200, json: {} });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [...api.snapshots.values()].map(snapshot => ({
          id: snapshot.collectionId,
          name: snapshot.collection.name,
          role: "owner",
          commercialStatus: "active",
          currency: snapshot.collection.currency,
        })),
      });
      return;
    }
    if (path === "/api/v1/groups") {
      const first = [...api.snapshots.values()][0];
      await route.fulfill({
        json: {
          id: first?.collectionId ?? COLLECTION_A,
          name: first?.collection.name ?? "Home",
          currency: "RUB",
          commercialStatus: "active",
          role: "owner",
        },
      });
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      const collectionId = decodeURIComponent(snapshotMatch[1]!);
      api.snapshotRequests.push(collectionId);
      if (options.onSnapshot && (await options.onSnapshot(collectionId, route, api))) {
        return;
      }
      const snapshot = api.snapshots.get(collectionId);
      if (!snapshot) {
        await route.fulfill({
          status: 404,
          json: { error: "not found", code: "not_found" },
          headers: { "Cache-Control": "no-store" },
        });
        return;
      }
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && method === "POST") {
      const collectionId = decodeURIComponent(commandMatch[1]!);
      const envelope = request.postDataJSON() as Record<string, unknown>;
      api.commands.push({ collectionId, envelope });
      if (options.onCommand && (await options.onCommand(collectionId, envelope, route, api))) {
        return;
      }
      await route.fulfill({
        status: 503,
        json: { error: "collection writes are closed", code: "write_paused" },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    if (path.includes("/api/v1/offline/collections/") && path.includes("/files/")) {
      await route.fulfill({
        status: 404,
        json: { error: "file is unavailable", code: "file_unavailable" },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    if (method === "GET") {
      await route.fulfill({ json: [] });
    } else {
      await route.fulfill({ json: {} });
    }
  });
  return api;
}

async function prepareSession(
  page: Page,
  context: BrowserContext,
  baseURL: string | undefined,
  options: { viewport?: { width: number; height: number } } = {}
): Promise<void> {
  if (options.viewport) {
    await page.setViewportSize(options.viewport);
  }
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function openSeededPage(page: Page, path: string, offlineNavigator = false): Promise<void> {
  if (offlineNavigator) {
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
    });
  }
  await page.goto(path);
}

async function readStore(page: Page, storeName: string): Promise<Array<Record<string, unknown>>> {
  return page.evaluate(async name => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open("thingatlas-offline");
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    try {
      if (!db.objectStoreNames.contains(name)) return [];
      return await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
        const tx = db.transaction(name, "readonly");
        const request = tx.objectStore(name).getAll();
        request.onsuccess = () => {
          const records = request.result as Array<Record<string, unknown>>;
          Promise.all(
            records.map(async record => {
              if (name === "outgoingFiles" && record.blob instanceof Blob) {
                return { ...record, blob: undefined, content: await record.blob.text() };
              }
              return record;
            })
          )
            .then(resolve)
            .catch(reject);
        };
        request.onerror = () => reject(request.error);
      });
    } finally {
      db.close();
    }
  }, storeName);
}

async function storeCounts(page: Page) {
  const names = ["copies", "files", "staging", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"];
  const result: Record<string, number> = {};
  for (const name of names) {
    result[name] = (await readStore(page, name)).length;
  }
  return result;
}

test.describe("Offline PWA outgoing queue UI", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("shows global pending changes and problems on mobile even for a collection without a queue", async ({
    page,
    context,
    baseURL,
  }) => {
    const snapshotA = makePreparedSnapshot(COLLECTION_A, "Home");
    const snapshotB = makePreparedSnapshot(COLLECTION_B, "Дача");
    await mockQueueApi(page, { snapshots: [snapshotA, snapshotB] });

    await prepareSession(page, context, baseURL, { viewport: { width: 390, height: 844 } });
    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        { snapshot: snapshotA },
        {
          snapshot: snapshotB,
          operations: [
            makeOperation(snapshotB, COLLECTION_B, {
              commandId: "bf000000-0000-4000-8000-000000000001",
              sequence: 1,
              status: "pending",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { name: "Pending drill" }, { name: "Cordless drill" }),
              localEffect: updateEffect(ENTITY_ID, { name: "Pending drill" }),
            }),
            makeOperation(snapshotB, COLLECTION_B, {
              commandId: "bf000000-0000-4000-8000-000000000002",
              sequence: 2,
              status: "paused",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { notes: "Paused note" }, { notes: "Battery is in the case" }),
              localEffect: updateEffect(ENTITY_ID, { notes: "Paused note" }),
              lastError: { code: "session_unverified", reason: "session_unverified", status: 401 },
            }),
            conflictOperation(snapshotB, COLLECTION_B, {
              commandId: "bf000000-0000-4000-8000-000000000003",
              sequence: 3,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
            }),
            makeOperation(snapshotB, COLLECTION_B, {
              commandId: "bf000000-0000-4000-8000-000000000004",
              sequence: 4,
              status: "requires_review",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { name: "Review drill" }, { name: "Cordless drill" }),
              localEffect: updateEffect(ENTITY_ID, { name: "Review drill" }),
              lastError: { code: "outcome_unknown", reason: "replay_window_closed" },
              result: {
                contractVersion: 1,
                commandId: "bf000000-0000-4000-8000-000000000004",
                status: "outcome_unknown",
                code: "replay_window_closed",
              },
            }),
          ],
        },
      ],
    });

    await openSeededPage(page, "/offline", true);
    const statusBar = page.getByTestId("offline-status");
    await expect(statusBar).toBeVisible();
    await expect(statusBar).toContainText("Очередь: 4");
    await expect(statusBar).toContainText("Проблемы: 2");
    const stateBox = await statusBar.locator(".offline-status-state").boundingBox();
    const queueBox = await statusBar.getByTestId("offline-status-queue").boundingBox();
    const linkBox = await statusBar.locator("a").boundingBox();
    expect(stateBox).not.toBeNull();
    expect(queueBox).not.toBeNull();
    expect(linkBox).not.toBeNull();
    expect(queueBox!.x).toBeGreaterThan(stateBox!.x + stateBox!.width + 24);
    expect(linkBox!.x + linkBox!.width - (queueBox!.x + queueBox!.width)).toBeLessThan(48);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    );
    expect(overflow).toBeLessThanOrEqual(0);

    const overview = page.getByTestId("offline-queue-overview");
    await expect(overview).toBeVisible();
    await expect(overview.getByTestId("offline-queue-total")).toContainText("Осталось отправить: 4");
    await expect(overview.getByTestId("offline-queue-category-sign_in-count")).toHaveText("1");
    await expect(overview.getByTestId("offline-queue-category-waiting-count")).toHaveText("1");
    await expect(overview.getByTestId("offline-queue-category-compare-count")).toHaveText("1");
    await expect(overview.getByTestId("offline-queue-category-decide-count")).toHaveText("1");

    // The selected collection has no queue, but mobile still shows the global remainder.
    const cardA = page.getByTestId(`offline-collection-${COLLECTION_A}`);
    await expect(cardA.getByTestId("offline-queue-panel")).toContainText("Нет сохранённых изменений для отправки");
    const cardB = page.getByTestId(`offline-collection-${COLLECTION_B}`);
    await expect(cardB.getByTestId("offline-queue-counts")).toContainText("Сохранено на устройстве: 1");
    await expect(cardB.getByTestId("offline-queue-counts")).toContainText("Пауза: 1");
    await expect(cardB.getByTestId("offline-queue-counts")).toContainText("Конфликт: 1");
    await expect(cardB.getByTestId("offline-queue-counts")).toContainText("Требует проверки: 1");
    await expect(cardB.getByTestId("offline-collection-signin")).toBeVisible();
    await expect(cardB.getByTestId("offline-collection-waiting")).toBeVisible();
    await expect(cardB.getByTestId("offline-collection-compare")).toBeVisible();
    await expect(cardB.getByTestId("offline-collection-decide")).toBeVisible();
    // Copy readiness is rendered separately from outgoing changes.
    await expect(cardB.getByTestId("offline-copy-activity")).toBeVisible();
    await expect(cardB.getByTestId("offline-queue-activity")).toBeVisible();

    // Counts survive closing/reopening the app because they live in IndexedDB.
    await page.reload();
    await expect(page.getByTestId("offline-status")).toContainText("Очередь: 4");
    await expect(page.getByTestId("offline-queue-total")).toContainText("Осталось отправить: 4");
    await expect(page.getByTestId("offline-queue-category-decide-count")).toHaveText("1");

    // A collection without a queue has no transfer prompt.
    await page.goto(`/offline/review?collection=${COLLECTION_A}`);
    await expect(page.getByTestId("offline-transfer-panel")).toHaveCount(0);
    await expect(page.getByTestId("offline-problems-empty")).toBeVisible();
  });

  test("confirmed loss of access deletes data and queue, while session expiry keeps them", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    const snapshot = makePreparedSnapshot(COLLECTION_A, "Home");
    await mockQueueApi(page, { snapshots: [snapshot] });

    await prepareSession(page, context, baseURL);
    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot,
          ...(browserName === "webkit"
            ? {}
            : { committedFiles: [{ fileId: examples.ids.attachmentPhoto!, content: "saved-photo" }] }),
          operations: [
            conflictOperation(snapshot, COLLECTION_A, {
              commandId: "cf000000-0000-4000-8000-000000000001",
              sequence: 1,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
            }),
            makeOperation(snapshot, COLLECTION_A, {
              commandId: "cf000000-0000-4000-8000-000000000002",
              sequence: 2,
              status: "paused",
              lastError: { code: "network_error", reason: "offline" },
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { notes: "Pending" }, { notes: "" }),
              localEffect: updateEffect(ENTITY_ID, { notes: "Pending" }),
            }),
          ],
        },
      ],
    });

    // The next confirmed check returns final loss of access.
    await page.route(`**/api/v1/offline/collections/${COLLECTION_A}/snapshot`, async route => {
      await route.fulfill({
        status: 403,
        json: { error: "collection access is unavailable", code: "collection_access_lost" },
        headers: { "Cache-Control": "no-store" },
      });
    });
    await openSeededPage(page, "/offline");
    const card = page.getByTestId(`offline-collection-${COLLECTION_A}`);
    await expect(card.getByTestId("offline-save-collection")).toBeVisible();
    await expect.poll(async () => (await storeCounts(page)).copies).toBe(0);
    expect(await storeCounts(page)).toEqual({
      copies: 0,
      files: 0,
      staging: 0,
      queue: 0,
      overlays: 0,
      confirmedResults: 0,
      outgoingFiles: 0,
      leases: 0,
    });
    await expect(page.getByTestId("offline-status")).toHaveCount(0);
    await page.close();

    // A fresh page simulates an expired session: 401 snapshot and command keep the copy and queue.
    const sessionPage = await context.newPage();
    const sessionSnapshot = makePreparedSnapshot(COLLECTION_A, "Home");
    await mockQueueApi(sessionPage, { snapshots: [sessionSnapshot] });
    await prepareSession(sessionPage, context, baseURL);
    await seedOffline(sessionPage, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot: sessionSnapshot,
          operations: [
            makeOperation(sessionSnapshot, COLLECTION_A, {
              commandId: "cf000000-0000-4000-8000-000000000003",
              sequence: 1,
              status: "pending",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { name: "Local drill" }, { name: "Cordless drill" }),
              localEffect: updateEffect(ENTITY_ID, { name: "Local drill" }),
            }),
          ],
        },
      ],
    });
    await sessionPage.route(`**/api/v1/offline/collections/${COLLECTION_A}/snapshot`, async route => {
      await route.fulfill({
        status: 401,
        json: examples.httpErrors.sessionUnverified,
        headers: { "Cache-Control": "no-store" },
      });
    });
    await sessionPage.route(`**/api/v1/offline/collections/${COLLECTION_A}/commands`, async route => {
      await route.fulfill({
        status: 401,
        json: examples.httpErrors.sessionUnverified,
        headers: { "Cache-Control": "no-store" },
      });
    });
    await openSeededPage(sessionPage, "/offline");
    await expect(sessionPage.getByTestId("offline-status")).toContainText("Очередь: 1");
    await expect(sessionPage.getByTestId("offline-collection-signin")).toBeVisible();
    expect((await storeCounts(sessionPage)).copies).toBe(1);
    expect((await storeCounts(sessionPage)).queue).toBe(1);
    await sessionPage.reload();
    await expect(sessionPage.getByTestId("offline-status")).toContainText("Очередь: 1");
    expect((await storeCounts(sessionPage)).copies).toBe(1);
    expect((await storeCounts(sessionPage)).queue).toBe(1);
    await sessionPage.close();
  });

  test("review compares values, accepts the server state, edits and resubmits, and handles unknown creations", async ({
    page,
    context,
    baseURL,
  }) => {
    const snapshot = makePreparedSnapshot(COLLECTION_A, "Home");
    await mockQueueApi(page, { snapshots: [snapshot] });

    await prepareSession(page, context, baseURL, { viewport: { width: 390, height: 844 } });
    const conflictName = "cf100000-0000-4000-8000-000000000001";
    const conflictNotes = "cf100000-0000-4000-8000-000000000002";
    const uncertainCommand = "cf100000-0000-4000-8000-000000000003";
    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot,
          operations: [
            conflictOperation(snapshot, COLLECTION_A, {
              commandId: conflictName,
              sequence: 1,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
              entityOverrides: { version: "ver_server" },
            }),
            conflictOperation(snapshot, COLLECTION_A, {
              commandId: conflictNotes,
              sequence: 2,
              field: "notes",
              local: "Local notes",
              expected: "Battery is in the case",
              server: "Server notes",
              entityOverrides: { name: "Server drill", version: "ver_server_notes" },
            }),
            uncertainCreateOperation(snapshot, COLLECTION_A, uncertainCommand, 3),
          ],
        },
      ],
    });
    await openSeededPage(page, "/offline", true);
    await expect(page.getByTestId("offline-queue-category-compare-count")).toHaveText("2");
    await expect(page.getByTestId("offline-queue-category-decide-count")).toHaveText("1");
    await page.getByTestId("offline-open-review").first().click();
    await expect(page).toHaveURL(/\/offline\/review\?collection=/);
    await expect(page.getByTestId("offline-review-back")).toBeVisible();

    const conflictCard = page.getByTestId(`offline-problem-${conflictName}`);
    await expect(conflictCard).toBeVisible();
    await expect(page.getByTestId(`offline-problem-status-${conflictName}`)).toContainText("Конфликт");
    const compareRow = page.getByTestId(`compare-row-${conflictName}-name`);
    await expect(compareRow).toContainText("Local drill");
    await expect(compareRow).toContainText("Server drill");
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    );
    expect(overflow).toBeLessThanOrEqual(0);

    const uncertainCard = page.getByTestId(`offline-problem-${uncertainCommand}`);
    await expect(uncertainCard).toContainText("Требует проверки");
    await expect(page.getByTestId(`uncertain-outcome-${uncertainCommand}`)).toContainText(
      "Исход старого создания неизвестен"
    );
    await expect(page.getByTestId(`local-record-${uncertainCommand}`)).toContainText("Mystery box");

    // Edit the local value and submit a new version with a new command ID and server expectations.
    await page.getByTestId(`offline-edit-${conflictName}-name`).fill("Fixed drill");
    await page.getByTestId(`resubmit-${conflictName}`).click();
    await expect(page.getByTestId(`offline-problem-${conflictName}`)).toHaveCount(0);
    let queue = await readStore(page, "queue");
    const resubmitted = queue.find(
      operation =>
        operation.commandId !== conflictName &&
        operation.type === "entity.update" &&
        (operation.intent as { scalars?: { set?: { name?: string } } }).scalars?.set?.name === "Fixed drill"
    );
    expect(resubmitted).toBeTruthy();
    expect(resubmitted!.commandId).not.toBe(conflictName);
    expect(resubmitted!.intent).toMatchObject({
      entityId: ENTITY_ID,
      scalars: { set: { name: "Fixed drill" }, expected: { name: "Server drill" } },
    });
    expect(queue.some(operation => operation.commandId === conflictName)).toBe(false);

    // Accept the server state for the notes conflict.
    await page.getByTestId(`accept-server-${conflictNotes}`).click();
    await expect(page.getByTestId(`offline-problem-${conflictNotes}`)).toHaveCount(0);
    queue = await readStore(page, "queue");
    expect(queue.some(operation => operation.commandId === conflictNotes)).toBe(false);
    const copies = await readStore(page, "copies");
    const confirmedEntity = (copies[0]!.snapshot as OfflineSnapshotV1).entities.find(
      entity => entity.id === ENTITY_ID
    )!;
    expect(confirmedEntity.notes).toBe("Server notes");

    // Unknown old creation is explicitly shown and can be discarded without silently retrying.
    await page.getByTestId(`discard-operation-${uncertainCommand}`).click();
    await expect(page.getByTestId(`offline-problem-${uncertainCommand}`)).toHaveCount(0);
    await expect(page.getByTestId("offline-problems-empty")).toBeVisible();
    queue = await readStore(page, "queue");
    expect(queue.some(operation => operation.commandId === uncertainCommand)).toBe(false);
    expect((await readStore(page, "overlays")).some(overlay => overlay.commandId === uncertainCommand)).toBe(false);
  });

  test("new membership offers transfer only for existing queue with a fresh snapshot and excludes deletes, moves and bulk", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    test.skip(
      browserName === "webkit",
      "Playwright WebKit ephemeral contexts cannot store Blobs in IndexedDB; a persistent context stores them"
    );
    const oldSnapshot = makePreparedSnapshot(COLLECTION_A, "Home", { snapshotVersion: "snap_old" });
    const newSnapshot = makePreparedSnapshot(COLLECTION_A, "Home", {
      snapshotVersion: "snap_new_membership",
      membershipId: NEW_MEMBERSHIP,
      instanceEpoch: NEW_EPOCH,
      entityName: "Server drill",
    });
    await mockQueueApi(page, { snapshots: [newSnapshot] });

    await prepareSession(page, context, baseURL);
    const oldUpdate = "cf200000-0000-4000-8000-000000000001";
    const oldCreate = "cf200000-0000-4000-8000-000000000002";
    const oldFile = "cf200000-0000-4000-8000-000000000003";
    const oldDelete = "cf200000-0000-4000-8000-000000000004";
    const oldMove = "cf200000-0000-4000-8000-000000000005";
    const oldBulk = "cf200000-0000-4000-8000-000000000006";
    const oldMissing = "cf200000-0000-4000-8000-000000000007";
    const membershipError = { code: "membership_changed", reason: "snapshot_basis_changed" };
    const createCommand = examples.commands.entityCreate as unknown as { payload: Record<string, unknown> };
    const fileCommand = examples.commands.attachmentCreateFile as unknown as {
      command: { payload: Record<string, unknown> };
    };
    const localCreateEntity = {
      ...oldSnapshot.entities.find(entity => entity.id === ENTITY_ID)!,
      id: NEW_ENTITY_ID,
      name: "Hex keys",
      assetId: "",
      attachments: [],
      fields: [],
      tagIds: [],
    };
    delete (localCreateEntity as { version?: string }).version;

    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot: newSnapshot,
          outgoingFiles: [{ fileId: ATTACHMENT_ID, commandId: oldFile, content: "hello" }],
          operations: [
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldUpdate,
              sequence: 1,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { name: "Local drill" }, { name: "Cordless drill" }),
              localEffect: updateEffect(ENTITY_ID, { name: "Local drill" }),
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldCreate,
              sequence: 2,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "entity.create",
              intent: structuredClone(createCommand.payload),
              localEffect: { kind: "entity.create", entity: localCreateEntity },
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldFile,
              sequence: 3,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "attachment.createFile",
              intent: structuredClone(fileCommand.command.payload),
              localEffect: {
                kind: "attachment.createFile",
                entityId: ENTITY_ID,
                attachmentId: ATTACHMENT_ID,
                attachmentType: "attachment",
                title: "offline-note.txt",
                primary: false,
                mimeType: "text/plain",
                sizeBytes: 5,
              },
              outgoingFileIds: [ATTACHMENT_ID],
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldDelete,
              sequence: 4,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "entity.delete",
              intent: { entityId: LOCATION_ATTIC, expectedVersion: "ver_old" },
              localEffect: { kind: "entity.delete", entityId: LOCATION_ATTIC },
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldMove,
              sequence: 5,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "entity.move",
              intent: {
                entityId: ENTITY_ID,
                set: { parentId: null },
                expected: {
                  parentId: LOCATION_ATTIC,
                  locationId: null,
                  entityTypeId: TYPE_ID,
                  syncChildEntityLocations: false,
                },
              },
              localEffect: { kind: "entity.move", entityId: ENTITY_ID, set: { parentId: null } },
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldBulk,
              sequence: 6,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              batchId: "batch-1",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { notes: "Bulk" }, { notes: "Battery is in the case" }),
              localEffect: updateEffect(ENTITY_ID, { notes: "Bulk" }),
            }),
            makeOperation(newSnapshot, COLLECTION_A, {
              commandId: oldMissing,
              sequence: 7,
              membershipId: OLD_MEMBERSHIP,
              instanceEpoch: OLD_EPOCH,
              status: "requires_review",
              lastError: membershipError,
              type: "entity.update",
              intent: updateIntent(MISSING_ENTITY_ID, { name: "Gone" }, { name: "Old" }),
              localEffect: updateEffect(MISSING_ENTITY_ID, { name: "Gone" }),
            }),
          ],
        },
      ],
    });

    await openSeededPage(page, `/offline/review?collection=${COLLECTION_A}`, true);
    const panel = page.getByTestId("offline-transfer-panel");
    await expect(panel).toBeVisible();
    await expect(page.getByTestId(`offline-transfer-${oldUpdate}`)).toHaveAttribute("data-state", "eligible");
    await expect(page.getByTestId(`offline-transfer-${oldCreate}`)).toHaveAttribute("data-state", "uncertain");
    await expect(page.getByTestId(`offline-transfer-${oldFile}`)).toHaveAttribute("data-state", "uncertain");
    await expect(page.getByTestId(`offline-transfer-${oldDelete}`)).toHaveAttribute("data-state", "excluded");
    await expect(page.getByTestId(`offline-transfer-${oldMove}`)).toHaveAttribute("data-state", "excluded");
    await expect(page.getByTestId(`offline-transfer-${oldBulk}`)).toHaveAttribute("data-state", "excluded");
    await expect(page.getByTestId(`offline-transfer-${oldMissing}`)).toHaveAttribute("data-state", "excluded");
    await expect(page.getByTestId(`offline-transfer-${oldDelete}`)).toContainText("Удаления не переносятся");
    await expect(page.getByTestId(`offline-transfer-${oldMove}`)).toContainText("Перемещения не переносятся");
    await expect(page.getByTestId(`offline-transfer-${oldBulk}`)).toContainText("Массовые действия не переносятся");
    await expect(page.getByTestId(`offline-transfer-${oldMissing}`)).toContainText("Запись больше недоступна");
    await expect(page.getByTestId(`transfer-uncertain-${oldCreate}`)).toContainText(
      "Исход старого создания неизвестен"
    );
    await expect(page.getByTestId(`transfer-select-${oldCreate}`)).toBeDisabled();
    await expect(page.getByTestId("offline-transfer-needs-snapshot")).toHaveCount(0);

    await page.getByTestId(`transfer-reconcile-${oldCreate}`).click();
    await page.getByTestId(`transfer-select-${oldCreate}`).check();
    await page.getByTestId(`transfer-reconcile-${oldFile}`).click();
    await page.getByTestId(`transfer-select-${oldFile}`).check();
    await page.getByTestId(`transfer-select-${oldUpdate}`).check();
    await page.getByTestId("transfer-apply").click();
    await expect(page.getByTestId(`offline-transfer-${oldUpdate}`)).toHaveCount(0);

    const queue = await readStore(page, "queue");
    const newOps = queue.filter(operation => operation.membershipId === NEW_MEMBERSHIP);
    expect(newOps).toHaveLength(3);
    expect(newOps.every(operation => operation.instanceEpoch === NEW_EPOCH && operation.batchId === null)).toBe(true);
    expect(newOps.map(operation => operation.commandId)).not.toContain(oldUpdate);
    expect(newOps.map(operation => operation.commandId)).not.toContain(oldCreate);
    expect(newOps.map(operation => operation.commandId)).not.toContain(oldFile);
    expect(queue.some(operation => operation.commandId === oldUpdate)).toBe(false);
    expect(queue.some(operation => operation.commandId === oldCreate)).toBe(false);
    expect(queue.some(operation => operation.commandId === oldFile)).toBe(false);
    expect(queue.some(operation => operation.commandId === oldDelete)).toBe(true);
    expect(queue.some(operation => operation.commandId === oldBulk)).toBe(true);
    const transferredUpdate = newOps.find(operation => operation.type === "entity.update")!;
    expect(transferredUpdate.intent).toMatchObject({
      entityId: ENTITY_ID,
      scalars: { set: { name: "Local drill" }, expected: { name: "Server drill" } },
    });
    const transferredCreate = newOps.find(operation => operation.type === "entity.create")!;
    expect(transferredCreate.intent).toMatchObject({ entityId: NEW_ENTITY_ID });
    const transferredFile = newOps.find(operation => operation.type === "attachment.createFile")!;
    expect(transferredFile.outgoingFileIds).toEqual([ATTACHMENT_ID]);
    const outgoing = await readStore(page, "outgoingFiles");
    expect(outgoing).toHaveLength(1);
    expect(outgoing[0]).toMatchObject({
      commandId: transferredFile.commandId,
      fileId: ATTACHMENT_ID,
      content: "hello",
    });

    // Old-membership cards only offer discard (accepting stale conflict state is refused);
    // excluded old operations remain resolvable by discarding them.
    await expect(page.getByTestId(`transfer-accept-server-${oldUpdate}`)).toHaveCount(0);
    await expect(page.getByTestId(`transfer-accept-server-${oldDelete}`)).toHaveCount(0);
    await expect(page.getByTestId(`transfer-discard-${oldDelete}`)).toBeVisible();
    await page.getByTestId(`transfer-discard-${oldDelete}`).click();
    await expect(page.getByTestId(`offline-transfer-${oldDelete}`)).toHaveCount(0);
    const queueAfterDiscard = await readStore(page, "queue");
    expect(queueAfterDiscard.some(operation => operation.commandId === oldDelete)).toBe(false);
    expect((await readStore(page, "overlays")).some(overlay => overlay.commandId === oldDelete)).toBe(false);
  });

  test("another open tab closes its copy work when offline is disabled in one tab", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(60_000);
    const snapshot = makePreparedSnapshot(COLLECTION_A, "Home");
    await mockQueueApi(page, { snapshots: [snapshot] });
    await prepareSession(page, context, baseURL);
    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot,
          operations: [
            conflictOperation(snapshot, COLLECTION_A, {
              commandId: "cf350000-0000-4000-8000-000000000001",
              sequence: 1,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
            }),
          ],
        },
      ],
    });
    await openSeededPage(page, "/offline", true);
    const firstCard = page.getByTestId(`offline-collection-${COLLECTION_A}`);
    await expect(firstCard.getByTestId("offline-collection-status")).toBeVisible({ timeout: 15_000 });

    const secondPage = await context.newPage();
    await mockQueueApi(secondPage, { snapshots: [snapshot] });
    await prepareSession(secondPage, context, baseURL);
    await openSeededPage(secondPage, "/offline", true);
    const secondCard = secondPage.getByTestId(`offline-collection-${COLLECTION_A}`);
    await expect(secondCard.getByTestId("offline-collection-status")).toBeVisible({ timeout: 15_000 });

    await firstCard.getByTestId("offline-remove-collection").click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("не отправлено правок: 1");
    await dialog.getByRole("button", { name: "Подтвердить" }).click();
    await expect(firstCard.getByTestId("offline-save-collection")).toBeVisible();

    // The other tab cancels its work and refreshes to the cleared copy without a manual reload.
    await expect(secondCard.getByTestId("offline-save-collection")).toBeVisible();
    await expect(secondPage.getByTestId("offline-status")).toHaveCount(0);
    expect((await storeCounts(secondPage)).queue).toBe(0);
    expect((await storeCounts(secondPage)).copies).toBe(0);
    await secondPage.close();
  });

  test("disabling offline confirms the collection queue count, keeps it on cancel and deletes only that scope on confirm", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(60_000);
    const snapshotA = makePreparedSnapshot(COLLECTION_A, "Home");
    const snapshotB = makePreparedSnapshot(COLLECTION_B, "Дача");
    await mockQueueApi(page, { snapshots: [snapshotA, snapshotB] });
    await prepareSession(page, context, baseURL);

    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot: snapshotA,
          operations: [
            conflictOperation(snapshotA, COLLECTION_A, {
              commandId: "cf300000-0000-4000-8000-000000000001",
              sequence: 1,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
            }),
            makeOperation(snapshotA, COLLECTION_A, {
              commandId: "cf300000-0000-4000-8000-000000000002",
              sequence: 2,
              status: "paused",
              lastError: { code: "network_error", reason: "offline" },
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { notes: "Pending" }, { notes: "" }),
              localEffect: updateEffect(ENTITY_ID, { notes: "Pending" }),
            }),
          ],
        },
        {
          snapshot: snapshotB,
          operations: [
            conflictOperation(snapshotB, COLLECTION_B, {
              commandId: "cf300000-0000-4000-8000-000000000003",
              sequence: 1,
              field: "name",
              local: "Local B",
              expected: "Cordless drill",
              server: "Server B",
            }),
          ],
        },
      ],
    });

    await openSeededPage(page, "/offline", true);
    const cardA = page.getByTestId(`offline-collection-${COLLECTION_A}`);
    const cardB = page.getByTestId(`offline-collection-${COLLECTION_B}`);
    await expect(cardA.getByTestId("offline-collection-status")).toBeVisible({ timeout: 15_000 });
    await cardA.getByTestId("offline-remove-collection").click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("не отправлено правок: 2");
    await expect(dialog).toContainText("может всё ещё завершиться");
    await dialog.getByRole("button", { name: "Отмена" }).click();
    await expect(dialog).toBeHidden();
    await expect(cardA.getByTestId("offline-remove-collection")).toBeVisible();
    expect((await storeCounts(page)).copies).toBe(2);
    expect((await storeCounts(page)).queue).toBe(3);
    expect((await storeCounts(page)).overlays).toBe(3);

    await cardA.getByTestId("offline-remove-collection").click();
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Подтвердить" }).click();
    await expect(cardA.getByTestId("offline-save-collection")).toBeVisible();
    await expect.poll(async () => (await storeCounts(page)).queue).toBe(1);
    const remainingCopies = await readStore(page, "copies");
    expect(remainingCopies).toHaveLength(1);
    expect(remainingCopies[0]!.collectionId).toBe(COLLECTION_B);
    const remainingQueue = await readStore(page, "queue");
    expect(remainingQueue).toHaveLength(1);
    expect(remainingQueue[0]!.collectionId).toBe(COLLECTION_B);
    expect((await storeCounts(page)).files).toBe(0);
    await expect(cardB.getByTestId("offline-queue-panel")).toContainText("Конфликт: 1");
  });

  test("sign-out shows the total count, keeps the queue on cancel, and purges all work on confirm including an in-flight command", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(60_000);
    const snapshotA = makePreparedSnapshot(COLLECTION_A, "Home");
    const snapshotB = makePreparedSnapshot(COLLECTION_B, "Дача");
    const commandGate = { release: () => {} };
    const heldCommand = new Promise<void>(resolve => {
      commandGate.release = resolve;
    });
    const api = await mockQueueApi(page, {
      snapshots: [snapshotA, snapshotB],
      onCommand: async (_collectionId, _envelope, route) => {
        await heldCommand;
        await route
          .fulfill({ status: 409, json: { error: "conflict", code: "precondition_conflict" } })
          .catch(() => undefined);
        return true;
      },
    });
    await prepareSession(page, context, baseURL, { viewport: { width: 1280, height: 900 } });
    await seedOffline(page, {
      selectedCollectionId: COLLECTION_A,
      collections: [
        {
          snapshot: snapshotA,
          operations: [
            makeOperation(snapshotA, COLLECTION_A, {
              commandId: "cf400000-0000-4000-8000-000000000001",
              sequence: 1,
              status: "pending",
              type: "entity.update",
              intent: updateIntent(ENTITY_ID, { name: "Pending drill" }, { name: "Cordless drill" }),
              localEffect: updateEffect(ENTITY_ID, { name: "Pending drill" }),
            }),
            conflictOperation(snapshotA, COLLECTION_A, {
              commandId: "cf400000-0000-4000-8000-000000000002",
              sequence: 2,
              field: "name",
              local: "Local drill",
              expected: "Cordless drill",
              server: "Server drill",
            }),
          ],
        },
        {
          snapshot: snapshotB,
          operations: [
            conflictOperation(snapshotB, COLLECTION_B, {
              commandId: "cf400000-0000-4000-8000-000000000003",
              sequence: 1,
              field: "name",
              local: "Local B",
              expected: "Cordless drill",
              server: "Server B",
            }),
          ],
        },
      ],
    });

    await openSeededPage(page, "/offline");
    await expect(page.getByTestId("offline-status")).toContainText("Очередь: 3", { timeout: 15_000 });
    await expect.poll(() => api.commands.length, { timeout: 15_000 }).toBeGreaterThan(0);

    const logout = page.getByTestId("logout-button");
    await expect(logout).toBeVisible();
    await logout.click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("не отправлено правок: 3");
    await expect(dialog).toContainText("может всё равно завершиться");
    await dialog.getByRole("button", { name: "Отмена" }).click();
    await expect(dialog).toBeHidden();
    await expect(page).toHaveURL(/\/offline$/);
    expect((await storeCounts(page)).copies).toBe(2);
    expect((await storeCounts(page)).queue).toBe(3);

    await logout.click();
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Подтвердить" }).click();
    await expect.poll(async () => (await storeCounts(page)).queue).toBe(0);
    commandGate.release();
    await page.waitForTimeout(150);
    expect(await storeCounts(page)).toEqual({
      copies: 0,
      files: 0,
      staging: 0,
      queue: 0,
      overlays: 0,
      confirmedResults: 0,
      outgoingFiles: 0,
      leases: 0,
    });
    await expect(page).not.toHaveURL(/\/offline$/);
  });
});
