import type { OfflineLabelSettings, OfflineSnapshotV1 } from "../../lib/offline/types";

export const INSTANCE_ID = "instance-1";
export const USER_A = "11111111-1111-4111-8111-111111111111";
export const USER_B = "22222222-2222-4222-8222-222222222222";
export const COLLECTION_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
export const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
export const TAG_ID = "33333333-3333-4333-8333-333333333333";
export const TYPE_ID = "44444444-4444-4444-8444-444444444444";
export const ENTITY_ID = "55555555-5555-4555-8555-555555555555";
export const ORIGINAL_ID = "66666666-6666-4666-8666-666666666666";
export const THUMBNAIL_ID = "77777777-7777-4777-8777-777777777777";

export interface SnapshotFixtureOptions {
  name?: string;
  entityName?: string;
  entityId?: string;
  capturedAt?: string;
  originalId?: string;
  thumbnailId?: string;
  includeOriginal?: boolean;
  includeThumbnail?: boolean;
  externalLink?: boolean;
  secret?: string;
  legacyLabelOrigins?: string[];
  labelSettings?: OfflineLabelSettings;
}

export function makeSnapshot(
  collectionId: string,
  snapshotVersion: string,
  options: SnapshotFixtureOptions = {}
): OfflineSnapshotV1 {
  const entityId = options.entityId ?? ENTITY_ID;
  const originalId = options.originalId ?? ORIGINAL_ID;
  const thumbnailId = options.thumbnailId ?? THUMBNAIL_ID;
  const includeOriginal = options.includeOriginal ?? true;
  const includeThumbnail = options.includeThumbnail ?? includeOriginal;
  const externalLink = options.externalLink ?? false;

  const attachments: OfflineSnapshotV1["entities"][number]["attachments"] = [];
  if (includeOriginal) {
    attachments.push({
      id: originalId,
      kind: "original",
      type: "photo",
      primary: true,
      title: "drill.jpg",
      mimeType: "image/jpeg",
      sizeBytes: 123456,
      externalLink,
      url: externalLink ? "https://example.com/photo.jpg" : null,
      ...(includeThumbnail ? { thumbnailId } : {}),
    });
  }
  if (includeThumbnail) {
    attachments.push({
      id: thumbnailId,
      kind: "thumbnail",
      parentAttachmentId: originalId,
      type: "photo",
      primary: false,
      title: "",
      mimeType: "image/jpeg",
      sizeBytes: 8192,
      externalLink: false,
      url: null,
    });
  }

  return {
    contractVersion: 1,
    snapshotVersion,
    collectionId,
    capturedAt: options.capturedAt ?? "2026-12-21T12:00:00Z",
    collection: {
      id: collectionId,
      name: options.name ?? "Home",
      currency: "RUB",
      legacyLabelOrigins: options.legacyLabelOrigins ?? [],
      labelSettings: options.labelSettings ?? {
        showDescription: false,
        showTags: false,
        showLocation: true,
      },
    },
    tags: [
      {
        id: TAG_ID,
        parentId: "00000000-0000-0000-0000-000000000000",
        name: "Tools",
        description: "",
        color: "",
        icon: "",
      },
    ],
    entityTypes: [
      {
        id: TYPE_ID,
        name: "Location",
        description: "",
        isLocation: true,
        icon: "",
      },
    ],
    entities: [
      {
        id: entityId,
        assetId: "000-001",
        name: options.entityName ?? "Cordless drill",
        description: "18 V",
        notes: "",
        quantity: 1,
        insured: false,
        archived: false,
        createdAt: "2026-01-01T10:00:00Z",
        updatedAt: "2026-02-01T10:00:00Z",
        parentId: null,
        locationId: null,
        entityTypeId: TYPE_ID,
        tagIds: [TAG_ID],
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
        fields: [
          {
            id: "88888888-8888-4888-8888-888888888888",
            type: "text",
            name: "Voltage",
            textValue: "18 V",
            numberValue: 0,
            booleanValue: false,
            timeValue: null,
          },
        ],
        attachments,
      },
    ],
  };
}

export function makeSnapshotWithSecrets(collectionId: string, snapshotVersion: string, secret: string) {
  const snapshot = makeSnapshot(collectionId, snapshotVersion);
  const record = snapshot as unknown as Record<string, unknown>;
  record.accessToken = secret;
  record.token = `${secret}-root`;
  (record.collection as unknown as Record<string, unknown>).sessionToken = `${secret}-collection`;
  (record.tags as unknown as Array<Record<string, unknown>>)[0]!.secret = `${secret}-tag`;
  (record.entityTypes as unknown as Array<Record<string, unknown>>)[0]!.credential = `${secret}-type`;
  const entity = (record.entities as unknown as Array<Record<string, unknown>>)[0]!;
  entity.password = `${secret}-entity`;
  const field = (entity.fields as unknown as Array<Record<string, unknown>>)[0]!;
  field.token = `${secret}-field`;
  const attachment = (entity.attachments as unknown as Array<Record<string, unknown>>)[0]!;
  attachment.downloadToken = `${secret}-attachment`;
  return record;
}

export function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type": "application/json",
      ...headers,
    },
  });
}

export function errorResponse(status: number, code: string, headers: Record<string, string> = {}): Response {
  return jsonResponse({ error: `error ${code}`, code }, status, headers);
}

export function truncatedResponse(): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(new TextEncoder().encode('{"contractVersion":1,"snapshotVersion":"snap'));
      controller.error(new Error("connection lost"));
    },
  });
  return new Response(stream, { status: 200, headers: { "Content-Type": "application/json" } });
}

export interface Deferred<T> {
  promise: Promise<T>;
  resolve(value: T): void;
  reject(error: unknown): void;
}

export function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

export async function waitForCalls(source: { calls: unknown[] }, count: number): Promise<void> {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (source.calls.length >= count) {
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 0));
  }
  throw new Error(`source was called ${source.calls.length} times, expected at least ${count}`);
}
