import { linkedCollectionId } from "../collection-link";
import { compareStrings, parseAssetIdString, snapshotAssetIdNumber } from "./search";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "./types";

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const SAFE_PATH_PATTERN = /^\/[A-Za-z0-9\-_/]*$/;
const ENTITY_PATH_PATTERN = /^\/(item|location)\/([^/]+)$/;
const ASSET_PATH_PATTERN = /^\/(?:a|assets)\/([A-Za-z0-9_-]+)$/;

export type LabelEntityKind = "item" | "location";

export interface ParsedRouteLabel {
  kind: "route";
  rawValue: string;
  path: string;
  collectionId: string | null;
}

export interface ParsedEntityLabel {
  kind: "entity";
  rawValue: string;
  path: string;
  entityId: string;
  entityKindHint: LabelEntityKind | null;
  collectionId: string | null;
}

export interface ParsedAssetLabel {
  kind: "asset";
  rawValue: string;
  path: string;
  assetId: string;
  collectionId: string | null;
}

export type ParsedQrLabel = ParsedRouteLabel | ParsedEntityLabel | ParsedAssetLabel;
export type LabelTarget = ParsedEntityLabel | ParsedAssetLabel;

export interface ParseQrOptions {
  /** Origin to require for absolute http(s) label URLs; defaults to the browser origin when available. */
  origin?: string | null;
  /** Previous label address origins of the target collection. */
  legacyLabelOrigins?: readonly string[];
}

export type SnapshotLabelResolution =
  | {
      kind: "entity";
      entityType: LabelEntityKind;
      entity: OfflineSnapshotEntity;
    }
  | {
      kind: "asset";
      assetId: string;
      matches: OfflineSnapshotEntity[];
    }
  | {
      kind: "not_found";
      target: "entity";
      entityId: string;
    }
  | {
      kind: "not_found";
      target: "asset";
      assetId: string;
    };

function collectionIdFromSearch(search: string): string | null {
  const params = new URLSearchParams(search);
  return linkedCollectionId({ collection: params.get("collection") ?? undefined });
}

function parseLabelUrl(rawValue: string): URL | null {
  if (/^https?:\/\//i.test(rawValue)) {
    try {
      return new URL(rawValue);
    } catch {
      return null;
    }
  }
  if (rawValue.startsWith("/")) {
    return new URL(rawValue, "http://thingatlas.local");
  }
  return null;
}

/** Return the valid collection query of a QR label value before origin checks. */
export function collectionIdFromQrValue(input: string): string | null {
  const rawValue = input.trim();
  if (!rawValue) {
    return null;
  }
  const url = parseLabelUrl(rawValue);
  return url ? collectionIdFromSearch(url.search) : null;
}

function normalizeOrigin(value: string | null | undefined): string | null {
  if (!value) {
    return null;
  }
  try {
    const url = new URL(value.trim());
    if (url.protocol !== "http:" && url.protocol !== "https:") {
      return null;
    }
    if (url.username || url.password || url.search || url.hash || url.pathname !== "/") {
      return null;
    }
    return url.origin;
  } catch {
    return null;
  }
}

function normalizeExpectedOrigin(value: string | null | undefined): string | null {
  if (!value) {
    return null;
  }
  return normalizeOrigin(value) ?? value.trim();
}

function legacyOriginSet(origins: readonly string[] | undefined): Set<string> {
  const result = new Set<string>();
  for (const entry of origins ?? []) {
    const origin = normalizeOrigin(entry);
    if (origin) {
      result.add(origin);
    }
  }
  return result;
}

function cleanPath(pathname: string): string {
  if (pathname.length <= 1) {
    return pathname;
  }
  return pathname.replace(/\/+$/, "");
}

function parseEntityPath(pathname: string): ParsedEntityLabel | null {
  const match = ENTITY_PATH_PATTERN.exec(pathname);
  if (!match) {
    return null;
  }
  const kind = match[1] as LabelEntityKind;
  const entityId = match[2]!;
  if (!UUID_PATTERN.test(entityId)) {
    return null;
  }
  return {
    kind: "entity",
    rawValue: "",
    path: `/${kind}/${entityId}`,
    entityId,
    entityKindHint: kind,
    collectionId: null,
  };
}

function parseAssetPath(pathname: string): ParsedAssetLabel | null {
  const match = ASSET_PATH_PATTERN.exec(pathname);
  if (!match) {
    return null;
  }
  const assetId = match[1]!;
  return {
    kind: "asset",
    rawValue: "",
    path: pathname.startsWith("/assets/") ? `/assets/${assetId}` : `/a/${assetId}`,
    assetId,
    collectionId: null,
  };
}

/**
 * Parse the text of a scanned QR code into a typed internal target.
 * Labels already printed by the server contain `/item/<uuid>`,
 * `/location/<uuid>` or the legacy `/a/<assetId>` route; other internal app
 * routes keep working as before. Absolute http(s) URLs from an origin listed
 * in `legacyLabelOrigins` are mapped to those same internal routes and only
 * accept `/item/<uuid>`, `/location/<uuid>`, `/a/<assetId>` and
 * `/assets/<assetId>`. Product barcodes are not part of this parser.
 */
export function parseQrValue(input: string, options: ParseQrOptions = {}): ParsedQrLabel | null {
  const rawValue = input.trim();
  if (!rawValue) {
    return null;
  }

  if (UUID_PATTERN.test(rawValue)) {
    return {
      kind: "entity",
      rawValue,
      path: "",
      entityId: rawValue,
      entityKindHint: null,
      collectionId: null,
    };
  }

  const legacyOrigins = legacyOriginSet(options.legacyLabelOrigins);
  const hasLegacyOption = options.legacyLabelOrigins !== undefined;
  const isAbsoluteUrl = /^https?:\/\//i.test(rawValue);
  const parsedUrl = parseLabelUrl(rawValue);
  if (!parsedUrl) {
    return null;
  }
  const url = parsedUrl;
  let legacyOrigin = false;
  if (isAbsoluteUrl) {
    const expectedOrigin = normalizeExpectedOrigin(
      options.origin !== undefined
        ? options.origin
        : typeof globalThis.location !== "undefined"
          ? globalThis.location.origin
          : null
    );
    if (expectedOrigin && url.origin === expectedOrigin) {
      legacyOrigin = false;
    } else if (legacyOrigins.has(url.origin)) {
      legacyOrigin = true;
    } else if (expectedOrigin || hasLegacyOption) {
      return null;
    } else {
      legacyOrigin = false;
    }
  }

  if (!SAFE_PATH_PATTERN.test(url.pathname)) {
    return null;
  }
  const pathname = cleanPath(url.pathname);
  const collectionId = collectionIdFromSearch(url.search);
  const entity = parseEntityPath(pathname);
  if (entity) {
    return { ...entity, rawValue, collectionId };
  }
  const asset = parseAssetPath(pathname);
  if (asset) {
    return { ...asset, rawValue, collectionId };
  }
  if (legacyOrigin) {
    return null;
  }
  return {
    kind: "route",
    rawValue,
    path: pathname,
    collectionId,
  };
}

export function withCollectionQuery(path: string, collectionId: string | null): string {
  if (!collectionId) {
    return path;
  }
  const separator = path.includes("?") ? "&" : "?";
  return `${path}${separator}collection=${encodeURIComponent(collectionId)}`;
}

export function buildLabelTargetPath(
  entityType: LabelEntityKind,
  entityId: string,
  collectionId: string | null
): string {
  return withCollectionQuery(`/${entityType}/${entityId}`, collectionId);
}

export function buildAssetListPath(assetId: string, collectionId: string | null): string {
  return withCollectionQuery(`/assets/${assetId}`, collectionId);
}

export function entityKindFromSnapshot(snapshot: OfflineSnapshotV1, entity: OfflineSnapshotEntity): LabelEntityKind {
  if (entity.entityTypeId) {
    const type = snapshot.entityTypes.find(candidate => candidate.id === entity.entityTypeId);
    if (type?.isLocation) {
      return "location";
    }
  }
  return "item";
}

export function resolveLabelInSnapshot(snapshot: OfflineSnapshotV1, parsed: LabelTarget): SnapshotLabelResolution;
export function resolveLabelInSnapshot(snapshot: OfflineSnapshotV1, parsed: ParsedRouteLabel): { kind: "route" };
export function resolveLabelInSnapshot(
  snapshot: OfflineSnapshotV1,
  parsed: ParsedQrLabel
): SnapshotLabelResolution | { kind: "route" };
export function resolveLabelInSnapshot(
  snapshot: OfflineSnapshotV1,
  parsed: ParsedQrLabel
): SnapshotLabelResolution | { kind: "route" } {
  if (parsed.kind === "route") {
    return { kind: "route" };
  }

  if (parsed.kind === "entity") {
    const entity = snapshot.entities.find(candidate => candidate.id === parsed.entityId);
    if (!entity) {
      return { kind: "not_found", target: "entity", entityId: parsed.entityId };
    }
    return { kind: "entity", entityType: entityKindFromSnapshot(snapshot, entity), entity };
  }

  const numeric = parseAssetIdString(parsed.assetId);
  const matches =
    numeric === null
      ? []
      : snapshot.entities
          .filter(entity => snapshotAssetIdNumber(entity.assetId) === numeric)
          .sort((left, right) => compareStrings(left.name, right.name) || compareStrings(left.id, right.id));
  if (matches.length === 0) {
    return { kind: "not_found", target: "asset", assetId: parsed.assetId };
  }
  return { kind: "asset", assetId: parsed.assetId, matches };
}
