import { encode, renderSVG } from "uqr";
import { parseAssetIdString, snapshotAssetIdNumber } from "./search";
import { applyCommandResult } from "./overlay";
import {
  isAcceptedResult,
  readWriteBasis,
  type OfflineCommandResult,
  type OfflineLocalView,
  type OfflineWriteEntity,
  type OfflineWriteSnapshot,
  type StoredOfflineOperation,
} from "./write-queue";
import { entityKindFromSnapshot, type LabelEntityKind } from "./labels";

export type OfflineLabelType = "item" | "location" | "asset" | "entity";

export interface OfflineLabelData {
  kind: LabelEntityKind | "asset";
  entityId: string;
  assetId: string;
  title: string;
  description: string;
  url: string;
}

export type OfflineLabelResolution =
  | { printable: true; label: OfflineLabelData }
  | { printable: false; reason: "not_found" | "not_confirmed"; entityId?: string };

export interface OfflineLabelRequest {
  type: OfflineLabelType;
  id: string;
  entityId?: string;
  baseURL?: string;
}

function normalizeBaseURL(baseURL: string | undefined): string {
  const origin =
    baseURL && baseURL.trim().length > 0
      ? baseURL.trim()
      : typeof globalThis.location !== "undefined"
        ? globalThis.location.origin
        : "";
  return origin.replace(/\/+$/, "");
}

function cloneSnapshot<T>(value: T): T {
  try {
    return structuredClone(value);
  } catch {
    return JSON.parse(JSON.stringify(value)) as T;
  }
}

function findEntityById(snapshot: OfflineWriteSnapshot, entityId: string): OfflineWriteEntity | null {
  return snapshot.entities.find(entity => entity.id === entityId) ?? null;
}

function findEntityByAssetId(
  snapshot: OfflineWriteSnapshot,
  assetId: string,
  preferredEntityId?: string
): OfflineWriteEntity | null {
  const numeric = parseAssetIdString(assetId);
  if (numeric === null) {
    return null;
  }
  const matches = snapshot.entities
    .filter(entity => snapshotAssetIdNumber(entity.assetId) === numeric)
    .sort((left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id));
  if (preferredEntityId) {
    const preferred = matches.find(entity => entity.id === preferredEntityId);
    if (preferred) {
      return preferred;
    }
  }
  return matches[0] ?? null;
}

function parentName(snapshot: OfflineWriteSnapshot, entity: OfflineWriteEntity): string {
  return entity.parentId ? (findEntityById(snapshot, entity.parentId)?.name ?? "") : "";
}

/**
 * Returns a snapshot containing only server-confirmed records: the confirmed
 * base plus accepted command results not yet reflected by that base. Pending,
 * paused, conflicting and review-local creations/duplicates are excluded from
 * label printing until the server accepts them.
 */
export function buildPrintableSnapshot(view: OfflineLocalView | null): OfflineWriteSnapshot | null {
  if (!view?.snapshot) {
    return null;
  }
  const base = (view.confirmedSnapshot ?? view.snapshot) as OfflineWriteSnapshot;
  if (!view.confirmedSnapshot) {
    return cloneSnapshot(view.snapshot as OfflineWriteSnapshot);
  }
  const confirmed = cloneSnapshot(base);
  const baseRevision = readWriteBasis(confirmed)?.stateRevision ?? -1;
  const accepted = view.operations
    .filter(
      (operation): operation is StoredOfflineOperation & { result: OfflineCommandResult } =>
        operation.status === "accepted" && Boolean(operation.result) && isAcceptedResult(operation.result!)
    )
    .filter(operation => (operation.result.stateRevision ?? baseRevision) > baseRevision)
    .sort(
      (left, right) =>
        (left.result.stateRevision ?? 0) - (right.result.stateRevision ?? 0) || left.sequence - right.sequence
    );
  for (const operation of accepted) {
    applyCommandResult(confirmed, operation.result);
  }
  return confirmed;
}

export function resolveOfflineLabelFromView(
  view: OfflineLocalView | null,
  request: OfflineLabelRequest
): OfflineLabelResolution {
  if (!view?.snapshot) {
    return { printable: false, reason: "not_found" };
  }
  const printableSnapshot = buildPrintableSnapshot(view);
  if (!printableSnapshot) {
    return { printable: false, reason: "not_found" };
  }
  const origin = normalizeBaseURL(request.baseURL);
  const visibleEntityId =
    request.type === "asset"
      ? findEntityByAssetId(printableSnapshot, request.id, request.entityId)?.id
      : (request.entityId ?? (request.type === "item" || request.type === "location" ? request.id : undefined));

  const visibleEntity = visibleEntityId ? findEntityById(printableSnapshot, visibleEntityId) : null;
  if (!visibleEntity) {
    const localVisibleId =
      request.entityId ?? (request.type === "item" || request.type === "location" ? request.id : undefined);
    const localEntity =
      localVisibleId !== undefined
        ? findEntityById(view.snapshot as OfflineWriteSnapshot, localVisibleId)
        : request.type === "asset"
          ? findEntityByAssetId(view.snapshot as OfflineWriteSnapshot, request.id, request.entityId)
          : null;
    return localEntity
      ? { printable: false, reason: "not_confirmed", entityId: localEntity.id }
      : { printable: false, reason: "not_found", ...(localVisibleId ? { entityId: localVisibleId } : {}) };
  }

  if (request.type === "location") {
    return {
      printable: true,
      label: {
        kind: "location",
        entityId: visibleEntity.id,
        assetId: visibleEntity.assetId,
        title: visibleEntity.name,
        description: "Homebox Location",
        url: `${origin}/location/${visibleEntity.id}`,
      },
    };
  }

  if (request.type === "item" || request.type === "entity") {
    const kind = entityKindFromSnapshot(printableSnapshot as never, visibleEntity as never);
    const parent = parentName(printableSnapshot, visibleEntity);
    return {
      printable: true,
      label: {
        kind,
        entityId: visibleEntity.id,
        assetId: visibleEntity.assetId,
        title: visibleEntity.name,
        description: parent ? `\nLocation: ${parent}` : "",
        url: `${origin}/${kind}/${visibleEntity.id}`,
      },
    };
  }

  const entity =
    request.entityId && findEntityById(printableSnapshot, request.entityId)
      ? findEntityById(printableSnapshot, request.entityId)
      : findEntityByAssetId(printableSnapshot, request.id, request.entityId);
  if (!entity || !entity.assetId) {
    return { printable: false, reason: "not_found" };
  }
  const parent = parentName(printableSnapshot, entity);
  return {
    printable: true,
    label: {
      kind: "asset",
      entityId: entity.id,
      assetId: entity.assetId,
      title: entity.assetId,
      description: parent ? `${entity.name}\nLocation: ${parent}` : entity.name,
      url: `${origin}/a/${entity.assetId}`,
    },
  };
}

export function renderQrSvgDataUrl(
  value: string,
  options: { pixelSize?: number; border?: number; whiteColor?: string; blackColor?: string } = {}
): string {
  const svg = renderSVG(value, {
    pixelSize: options.pixelSize ?? 6,
    border: options.border ?? 0,
    whiteColor: options.whiteColor ?? "#ffffff",
    blackColor: options.blackColor ?? "#000000",
    ecc: "M",
  });
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

interface Canvas2DContext {
  fillStyle: string;
  strokeStyle: string;
  font: string;
  textBaseline: string;
  fillRect(x: number, y: number, width: number, height: number): void;
  strokeRect(x: number, y: number, width: number, height: number): void;
  measureText(text: string): { width: number };
  fillText(text: string, x: number, y: number): void;
}

interface LabelCanvas {
  width: number;
  height: number;
  getContext(type: "2d"): Canvas2DContext | null;
  toDataURL(type?: string): string;
}

function drawQrMatrix(context: Canvas2DContext, value: string, x: number, y: number, size: number): void {
  const matrix = encode(value, { border: 0, ecc: "M" }).data;
  const moduleSize = size / matrix.length;
  context.fillStyle = "#000000";
  for (let row = 0; row < matrix.length; row += 1) {
    for (let column = 0; column < matrix[row]!.length; column += 1) {
      if (matrix[row]![column]) {
        context.fillRect(x + column * moduleSize, y + row * moduleSize, Math.ceil(moduleSize), Math.ceil(moduleSize));
      }
    }
  }
}

function wrapCanvasLines(context: Canvas2DContext, text: string, maxWidth: number): string[] {
  const lines: string[] = [];
  for (const paragraph of text.split("\n")) {
    const words = paragraph.split(/\s+/).filter(Boolean);
    if (words.length === 0) {
      lines.push("");
      continue;
    }
    let current = words[0]!;
    for (const word of words.slice(1)) {
      const candidate = `${current} ${word}`;
      if (context.measureText(candidate).width <= maxWidth) {
        current = candidate;
      } else {
        lines.push(current);
        current = word;
      }
    }
    lines.push(current);
  }
  return lines;
}

/**
 * Draw a printable label PNG locally without any server request. The QR code
 * encodes the same item/location/asset address rules as the online labelmaker.
 */
export function renderOfflineLabelPng(label: OfflineLabelData): string {
  const width = 480;
  const height = 180;
  const qrSize = 150;
  const margin = 14;
  const canvas = document.createElement("canvas") as unknown as LabelCanvas;
  canvas.width = width;
  canvas.height = height;
  const context = canvas.getContext("2d");
  if (!context) {
    return renderQrSvgDataUrl(label.url, { pixelSize: 4, border: 1 });
  }
  context.fillStyle = "#ffffff";
  context.fillRect(0, 0, width, height);
  drawQrMatrix(context, label.url, margin, margin, qrSize);
  const textX = margin + qrSize + 14;
  const maxTextWidth = width - textX - margin;
  context.textBaseline = "top";
  let y = margin;
  context.fillStyle = "#000000";
  context.font = "bold 20px sans-serif";
  for (const line of wrapCanvasLines(context, label.title, maxTextWidth).slice(0, 2)) {
    context.fillText(line, textX, y);
    y += 24;
  }
  y += 4;
  context.font = "14px sans-serif";
  const descriptionLines = wrapCanvasLines(context, label.description.trim(), maxTextWidth);
  for (const line of descriptionLines.slice(0, 7)) {
    context.fillText(line, textX, y);
    y += 18;
  }
  context.strokeStyle = "#000000";
  context.strokeRect(0.5, 0.5, width - 1, height - 1);
  return canvas.toDataURL("image/png");
}

/** Build a printable snapshot of confirmed records for the bulk label generator. */
export function buildPrintableLabelItems(view: OfflineLocalView | null): OfflineWriteSnapshot | null {
  return buildPrintableSnapshot(view);
}
