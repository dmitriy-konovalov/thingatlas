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
import { normalizeLabelSettings, type OfflineLabelSettings } from "./types";

export type OfflineLabelType = "item" | "location" | "asset" | "entity";

export interface OfflineLabelData {
  kind: LabelEntityKind | "asset";
  entityId: string;
  assetId: string;
  title: string;
  /** Secondary line below the title (asset item name or "Homebox Location"). */
  name?: string;
  /** Entity description (distinct from the entity name). */
  description: string;
  tags?: string[];
  /** Direct parent location name; empty for location labels. */
  location?: string;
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

function compareLabelTags(left: string, right: string): number {
  const leftLower = left.toLowerCase();
  const rightLower = right.toLowerCase();
  if (leftLower !== rightLower) {
    return leftLower < rightLower ? -1 : 1;
  }
  return left < right ? -1 : left > right ? 1 : 0;
}

function entityTagNames(snapshot: OfflineWriteSnapshot, entity: OfflineWriteEntity): string[] {
  const namesById = new Map(snapshot.tags.map(tag => [tag.id, tag.name]));
  const names = (entity.tagIds ?? [])
    .map(tagId => namesById.get(tagId))
    .filter((name): name is string => typeof name === "string");
  return sortLabelTags(names);
}

function locationLabelData(origin: string, entity: OfflineWriteEntity, tags: string[]): OfflineLabelData {
  return {
    kind: "location",
    entityId: entity.id,
    assetId: entity.assetId,
    title: entity.name,
    name: "Homebox Location",
    description: entity.description,
    tags,
    location: "",
    url: `${origin}/location/${entity.id}`,
  };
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

  const visibleTags = entityTagNames(printableSnapshot, visibleEntity);
  if (request.type === "location") {
    return {
      printable: true,
      label: locationLabelData(origin, visibleEntity, visibleTags),
    };
  }

  if (request.type === "item" || request.type === "entity") {
    const kind = entityKindFromSnapshot(printableSnapshot as never, visibleEntity as never);
    if (kind === "location") {
      return {
        printable: true,
        label: locationLabelData(origin, visibleEntity, visibleTags),
      };
    }
    return {
      printable: true,
      label: {
        kind,
        entityId: visibleEntity.id,
        assetId: visibleEntity.assetId,
        title: visibleEntity.name,
        name: "",
        description: visibleEntity.description,
        tags: visibleTags,
        location: parentName(printableSnapshot, visibleEntity),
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
  return {
    printable: true,
    label: {
      kind: "asset",
      entityId: entity.id,
      assetId: entity.assetId,
      title: entity.assetId,
      name: entity.name,
      description: entity.description,
      tags: entityTagNames(printableSnapshot, entity),
      location: parentName(printableSnapshot, entity),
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

// The same 24x24 monochrome contours as backend/pkgs/labelmaker.
const TAG_ICON_ROWS = [
  "........................",
  "........................",
  "........................",
  "........................",
  "...#########............",
  "...#.......##...........",
  "...#..###...##..........",
  "...#.#####...##.........",
  "...#.#####....##........",
  "...#..###......##.......",
  "...#............##......",
  "...##............##.....",
  "....##...........##.....",
  ".....##.........##......",
  "......##.......##.......",
  ".......##.....##........",
  "........##...##.........",
  ".........##.##..........",
  "..........###...........",
  "...........#............",
  "........................",
  "........................",
  "........................",
  "........................",
] as const;

const LOCATION_ICON_ROWS = [
  "........................",
  "........................",
  "..........####..........",
  "........########........",
  ".......##......##.......",
  "......##........##......",
  "......#..........#......",
  ".....##...####...##.....",
  ".....##...####...##.....",
  ".....##...####...##.....",
  ".....##...####...##.....",
  "......#..........#......",
  "......##........##......",
  ".......##......##.......",
  ".......##########.......",
  "........########........",
  "........##....##........",
  ".........##..##.........",
  ".........##..##.........",
  "..........####..........",
  "..........####..........",
  "...........##...........",
  "........................",
  "........................",
] as const;

const LABEL_ICON_GRID = 24;

function sortLabelTags(tags: readonly string[] | undefined): string[] {
  const names: string[] = [];
  for (const tag of tags ?? []) {
    const trimmed = tag.trim();
    if (trimmed) {
      names.push(trimmed);
    }
  }
  return names.sort(compareLabelTags);
}

function drawLabelIconGrid(
  context: Canvas2DContext,
  rows: readonly string[],
  x: number,
  y: number,
  size: number
): void {
  const cell = size / LABEL_ICON_GRID;
  context.fillStyle = "#000000";
  for (let row = 0; row < LABEL_ICON_GRID; row += 1) {
    const line = rows[row];
    if (!line) {
      continue;
    }
    for (let column = 0; column < LABEL_ICON_GRID; column += 1) {
      if (line[column] !== "#") {
        continue;
      }
      const x0 = x + Math.round(column * cell);
      const x1 = x + Math.round((column + 1) * cell);
      const y0 = y + Math.round(row * cell);
      const y1 = y + Math.round((row + 1) * cell);
      context.fillRect(x0, y0, Math.max(1, x1 - x0), Math.max(1, y1 - y0));
    }
  }
}

/**
 * Draw a printable label PNG locally without any server request. The QR code
 * encodes the same item/location/asset address rules as the online labelmaker.
 */
interface PlannedCanvasLine {
  text: string;
  font: string;
  lineHeight: number;
  indent: number;
  iconRows?: readonly string[];
  iconSize?: number;
  iconGap?: number;
  hasIcon: boolean;
}

export function renderOfflineLabelPng(label: OfflineLabelData, settings?: Partial<OfflineLabelSettings>): string {
  const activeSettings = normalizeLabelSettings(settings);
  const width = 480;
  const minHeight = 180;
  const qrSize = 150;
  const margin = 14;
  const canvas = document.createElement("canvas") as unknown as LabelCanvas;
  canvas.width = width;
  canvas.height = minHeight;
  const context = canvas.getContext("2d");
  if (!context) {
    return renderQrSvgDataUrl(label.url, { pixelSize: 4, border: 1 });
  }

  const textX = margin + qrSize + 14;
  const rightMaxWidth = width - textX - margin;
  const fullMaxWidth = width - margin * 2;
  const titleFont = "bold 20px sans-serif";
  const titleLineHeight = 24;

  context.font = titleFont;
  const titleLines = wrapCanvasLines(context, label.title.trim(), rightMaxWidth).slice(0, 2);
  const titleHeight = titleLines.length * titleLineHeight;

  type CanvasBlock = Omit<PlannedCanvasLine, "text" | "hasIcon"> & { text: string };
  const blocks: CanvasBlock[] = [];
  if (label.name?.trim()) {
    blocks.push({ text: label.name.trim(), font: "16px sans-serif", lineHeight: 20, indent: 0 });
  }
  if (activeSettings.showDescription && label.description.trim()) {
    blocks.push({ text: label.description.trim(), font: "13px sans-serif", lineHeight: 16, indent: 0 });
  }
  if (activeSettings.showTags) {
    const tags = sortLabelTags(label.tags);
    if (tags.length > 0) {
      blocks.push({
        text: tags.join(", "),
        font: "13px sans-serif",
        lineHeight: 18,
        indent: 16 + 4,
        iconRows: TAG_ICON_ROWS,
        iconSize: 16,
        iconGap: 4,
      });
    }
  }
  if (activeSettings.showLocation && label.kind !== "location" && label.location?.trim()) {
    blocks.push({
      text: label.location.trim(),
      font: "13px sans-serif",
      lineHeight: 18,
      indent: 16 + 4,
      iconRows: LOCATION_ICON_ROWS,
      iconSize: 16,
      iconGap: 4,
    });
  }

  const rightLines: PlannedCanvasLine[] = [];
  const bottomLines: PlannedCanvasLine[] = [];
  let rightRemainingHeight = qrSize - titleHeight;
  let bottomMode = false;

  for (const block of blocks) {
    const makeLine = (text: string, hasIcon: boolean, indent: number): PlannedCanvasLine => ({
      text,
      font: block.font,
      lineHeight: block.lineHeight,
      indent,
      ...(block.iconRows ? { iconRows: block.iconRows, iconSize: block.iconSize, iconGap: block.iconGap } : {}),
      hasIcon,
    });

    if (bottomMode) {
      context.font = block.font;
      const lines = wrapCanvasLines(context, block.text, Math.max(1, fullMaxWidth - block.indent));
      lines.forEach((line, index) => {
        bottomLines.push(makeLine(line, index === 0 && Boolean(block.iconRows), block.indent));
      });
      continue;
    }

    context.font = block.font;
    const wrapped = wrapCanvasLines(context, block.text, Math.max(1, rightMaxWidth - block.indent));
    const fitCount = Math.min(wrapped.length, Math.max(0, Math.floor(rightRemainingHeight / block.lineHeight)));
    if (fitCount === wrapped.length) {
      wrapped.forEach((line, index) => {
        rightLines.push(makeLine(line, index === 0 && Boolean(block.iconRows), block.indent));
      });
      rightRemainingHeight -= wrapped.length * block.lineHeight;
      continue;
    }

    bottomMode = true;
    const rightPart = wrapped.slice(0, fitCount);
    rightPart.forEach((line, index) => {
      rightLines.push(makeLine(line, index === 0 && Boolean(block.iconRows), block.indent));
    });
    rightRemainingHeight -= rightPart.length * block.lineHeight;
    const remainingText = fitCount === 0 ? block.text : wrapped.slice(fitCount).join(" ");
    context.font = block.font;
    const overflow = wrapCanvasLines(context, remainingText, Math.max(1, fullMaxWidth - block.indent));
    overflow.forEach((line, index) => {
      bottomLines.push(makeLine(line, fitCount === 0 && index === 0 && Boolean(block.iconRows), block.indent));
    });
  }

  const rightHeight = rightLines.reduce((sum, line) => sum + line.lineHeight, 0);
  const bottomHeight = bottomLines.reduce((sum, line) => sum + line.lineHeight, 0);
  let neededHeight = margin + titleHeight + 4 + rightHeight;
  let bottomStartY = 0;
  if (bottomLines.length > 0) {
    bottomStartY = Math.max(margin + qrSize + 10, neededHeight);
    neededHeight = bottomStartY + bottomHeight + margin;
  }
  const height = Math.max(minHeight, neededHeight);
  canvas.height = height;

  context.fillStyle = "#ffffff";
  context.fillRect(0, 0, width, height);
  drawQrMatrix(context, label.url, margin, margin, qrSize);
  context.textBaseline = "top";
  context.fillStyle = "#000000";

  let y = margin;
  context.font = titleFont;
  for (const line of titleLines) {
    context.fillText(line, textX, y);
    y += titleLineHeight;
  }
  y += 4;

  const drawLines = (lines: PlannedCanvasLine[], baseX: number, startY: number): void => {
    let lineY = startY;
    for (const line of lines) {
      if (line.hasIcon && line.iconRows && line.iconSize) {
        drawLabelIconGrid(
          context,
          line.iconRows,
          baseX,
          lineY + Math.max(0, Math.round((line.lineHeight - line.iconSize) / 2)),
          line.iconSize
        );
        context.fillStyle = "#000000";
      }
      context.font = line.font;
      context.fillText(line.text, baseX + line.indent, lineY);
      lineY += line.lineHeight;
    }
  };
  drawLines(rightLines, textX, y);
  if (bottomLines.length > 0) {
    drawLines(bottomLines, margin, bottomStartY);
  }

  context.strokeStyle = "#000000";
  context.strokeRect(0.5, 0.5, width - 1, height - 1);
  return canvas.toDataURL("image/png");
}

/** Build a printable snapshot of confirmed records for the bulk label generator. */
export function buildPrintableLabelItems(view: OfflineLocalView | null): OfflineWriteSnapshot | null {
  return buildPrintableSnapshot(view);
}
