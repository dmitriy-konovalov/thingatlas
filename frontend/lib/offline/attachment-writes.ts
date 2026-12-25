import { createUuid } from "../api/idempotency";
import type {
  OfflineLocalEffect,
  OfflineOperationDraft,
  OfflineOutgoingFileInput,
  OfflineQueuedOperation,
  OfflineWriteAttachment,
  StoredOfflineOperation,
} from "./write-queue";

export const OFFLINE_ATTACHMENT_TYPES = ["photo", "manual", "warranty", "attachment", "receipt"] as const;
export type OfflineAttachmentType = (typeof OFFLINE_ATTACHMENT_TYPES)[number];

const OFFLINE_ATTACHMENT_TYPE_SET = new Set<string>(OFFLINE_ATTACHMENT_TYPES);
const PHOTO_EXTENSIONS = new Set([
  ".jpg",
  ".jpeg",
  ".png",
  ".webp",
  ".gif",
  ".bmp",
  ".tiff",
  ".avif",
  ".ico",
  ".heic",
  ".jxl",
]);
const SHA256_PATTERN = /^[0-9a-f]{64}$/;

export interface OfflineAttachmentDraftOptions {
  commandId?: string;
  dependsOn?: readonly string[];
  createId?: () => string;
}

function defaultCreateId(): string {
  return createUuid();
}

function uniqueStrings(values: readonly (string | null | undefined)[] | undefined): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const value of values ?? []) {
    if (typeof value !== "string" || value.length === 0 || seen.has(value)) {
      continue;
    }
    seen.add(value);
    result.push(value);
  }
  return result;
}

export function isOfflineAttachmentType(value: string): value is OfflineAttachmentType {
  return OFFLINE_ATTACHMENT_TYPE_SET.has(value.toLowerCase());
}

export function normalizeOfflineAttachmentType(value: string | null | undefined): OfflineAttachmentType | null {
  const normalized = typeof value === "string" ? value.trim().toLowerCase() : "";
  return OFFLINE_ATTACHMENT_TYPE_SET.has(normalized) ? (normalized as OfflineAttachmentType) : null;
}

export function inferOfflineAttachmentTypeFromName(name: string): OfflineAttachmentType {
  const trimmed = name.trim().toLowerCase();
  const dot = trimmed.lastIndexOf(".");
  const extension = dot >= 0 ? trimmed.slice(dot) : "";
  return PHOTO_EXTENSIONS.has(extension) ? "photo" : "attachment";
}

/**
 * Match the existing upload filename rules used by the offline server command:
 * keep only the base name and strip path separators and parent references.
 */
export function sanitizeOfflineAttachmentName(name: string): string {
  if (typeof name !== "string") {
    return "";
  }
  const separator = Math.max(name.lastIndexOf("/"), name.lastIndexOf("\\"));
  let base = separator >= 0 ? name.slice(separator + 1) : name;
  base = base.replaceAll("..", "").replaceAll("/", "").replaceAll("\\", "");
  return base.trim();
}

export function normalizeOfflineAttachmentMimeType(value: string | null | undefined): string {
  const raw = typeof value === "string" ? value.trim().toLowerCase() : "";
  if (!raw) {
    return "application/octet-stream";
  }
  const base = raw.split(";", 1)[0]!.trim();
  return base || "application/octet-stream";
}

export function safeOfflineExternalLinkUrl(value: string): string | null {
  const trimmed = typeof value === "string" ? value.trim() : "";
  if (!trimmed) {
    return null;
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return null;
  }
  if (!parsed.hostname || parsed.username || parsed.password) {
    return null;
  }
  return trimmed;
}

export function sanitizeOfflineExternalAttachmentTitle(url: string): string {
  const safe = safeOfflineExternalLinkUrl(url);
  if (!safe) {
    return "";
  }
  try {
    const parsed = new URL(safe);
    parsed.username = "";
    parsed.password = "";
    parsed.search = "";
    parsed.hash = "";
    return parsed.toString();
  } catch {
    return "";
  }
}

async function sha256HexFromBytes(bytes: Uint8Array): Promise<string> {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) {
    throw new Error("SHA-256 is unavailable");
  }
  const digest = await subtle.digest("SHA-256", bytes as unknown as BufferSource);
  return [...new Uint8Array(digest)].map(byte => byte.toString(16).padStart(2, "0")).join("");
}

/** Lowercase hex SHA-256 of the exact bytes that will be uploaded. */
export async function sha256Hex(blob: Blob): Promise<string> {
  return sha256HexFromBytes(new Uint8Array(await blob.arrayBuffer()));
}

export interface OfflineAttachmentCreateFileValues {
  entityId: string;
  attachmentId?: string;
  attachmentType: OfflineAttachmentType | string;
  title: string;
  primary?: boolean;
  mimeType: string;
  sizeBytes: number;
  sha256: string;
  expectedPrimaryPhotoId?: string | null;
}

function requireNonEmpty(value: string, name: string): string {
  const trimmed = typeof value === "string" ? value.trim() : "";
  if (!trimmed) {
    throw new Error(`${name} is required`);
  }
  return trimmed;
}

/**
 * Build one `attachment.createFile` command plus its local overlay and
 * outgoing-file reference. The file bytes stay in the separate outgoing store
 * while the command itself only carries metadata and the SHA-256 digest.
 */
export function buildAttachmentCreateFileDraft(
  values: OfflineAttachmentCreateFileValues,
  options: OfflineAttachmentDraftOptions = {}
): OfflineOperationDraft {
  const createId = options.createId ?? defaultCreateId;
  const entityId = requireNonEmpty(values.entityId, "entityId");
  const attachmentId = values.attachmentId?.trim() || createId();
  if (!attachmentId) {
    throw new Error("attachmentId is required");
  }
  const attachmentType = normalizeOfflineAttachmentType(values.attachmentType);
  if (!attachmentType) {
    throw new Error("attachmentType is invalid");
  }
  const title = sanitizeOfflineAttachmentName(values.title);
  if (!title) {
    throw new Error("title is required");
  }
  const primary = Boolean(values.primary);
  if (primary && attachmentType !== "photo") {
    throw new Error("primary requires a photo attachment");
  }
  const sizeBytes = Number(values.sizeBytes);
  if (!Number.isFinite(sizeBytes) || sizeBytes < 0) {
    throw new Error("sizeBytes is invalid");
  }
  const sha256 = String(values.sha256 ?? "").toLowerCase();
  if (!SHA256_PATTERN.test(sha256)) {
    throw new Error("sha256 is invalid");
  }
  const mimeType = normalizeOfflineAttachmentMimeType(values.mimeType);
  const payload: Record<string, unknown> = {
    attachmentId,
    entityId,
    attachmentType,
    title,
    primary,
    mimeType,
    sizeBytes,
    sha256,
  };
  if (primary) {
    payload.expectedPrimaryPhotoId = values.expectedPrimaryPhotoId ?? null;
  }

  const attachment: OfflineWriteAttachment = {
    id: attachmentId,
    kind: "original",
    type: attachmentType,
    primary,
    title,
    mimeType,
    sizeBytes,
    externalLink: false,
    url: null,
  };

  return {
    commandId: options.commandId ?? createId(),
    type: "attachment.createFile",
    intent: payload,
    dependsOn: uniqueStrings(options.dependsOn),
    localEffect: {
      kind: "attachment.createFile",
      entityId,
      attachmentId,
      attachmentType,
      title,
      primary,
      mimeType,
      sizeBytes,
      attachment,
    },
    outgoingFileIds: [attachmentId],
  };
}

export function attachmentOutgoingFileInput(
  draft: OfflineOperationDraft,
  blob: Blob,
  mimeType: string
): OfflineOutgoingFileInput {
  const attachment = draft.localEffect.attachment;
  const fileId =
    draft.outgoingFileIds?.[0] ??
    (typeof draft.localEffect.attachmentId === "string" ? draft.localEffect.attachmentId : "");
  if (!fileId || !attachment) {
    throw new Error("attachment draft has no outgoing file");
  }
  return {
    fileId,
    blob,
    mimeType: normalizeOfflineAttachmentMimeType(mimeType),
    sizeBytes: attachment.sizeBytes,
    kind: "original",
    title: attachment.title,
  };
}

export interface OfflineAttachmentCreateLinkValues {
  entityId: string;
  attachmentId?: string;
  sourceType?: string;
  externalId: string;
  title?: string;
  attachmentType?: OfflineAttachmentType | string;
}

/**
 * Build one `attachment.createLink` command. The URL is metadata only and is
 * never downloaded or fetched as bytes.
 */
export function buildAttachmentCreateLinkDraft(
  values: OfflineAttachmentCreateLinkValues,
  options: OfflineAttachmentDraftOptions = {}
): OfflineOperationDraft {
  const createId = options.createId ?? defaultCreateId;
  const entityId = requireNonEmpty(values.entityId, "entityId");
  const attachmentId = values.attachmentId?.trim() || createId();
  if (!attachmentId) {
    throw new Error("attachmentId is required");
  }
  const sourceType = (values.sourceType ?? "link").trim().toLowerCase();
  if (sourceType !== "link") {
    throw new Error("sourceType is invalid");
  }
  const externalId = safeOfflineExternalLinkUrl(values.externalId);
  if (!externalId) {
    throw new Error("externalId is invalid");
  }
  const title = (values.title ?? "").trim() || sanitizeOfflineExternalAttachmentTitle(externalId);
  const attachmentType = normalizeOfflineAttachmentType(values.attachmentType ?? "attachment") ?? "attachment";

  const attachment: OfflineWriteAttachment = {
    id: attachmentId,
    kind: "original",
    type: attachmentType,
    primary: false,
    title,
    mimeType: "link/url",
    sizeBytes: 0,
    externalLink: true,
    url: externalId,
  };

  return {
    commandId: options.commandId ?? createId(),
    type: "attachment.createLink",
    intent: {
      attachmentId,
      entityId,
      sourceType,
      externalId,
      title,
      attachmentType,
    },
    dependsOn: uniqueStrings(options.dependsOn),
    localEffect: {
      kind: "attachment.createLink",
      entityId,
      attachmentId,
      attachmentType,
      title,
      primary: false,
      mimeType: "link/url",
      sizeBytes: 0,
      url: externalId,
      attachment,
    },
  };
}

export interface OfflineAttachmentUpdateValues {
  title?: string;
  type?: string;
  primary?: boolean;
}

export interface OfflineAttachmentUpdateContext extends OfflineAttachmentDraftOptions {
  /** Current primary photo ID of the parent entity in the local view. */
  currentPrimaryPhotoId?: string | null;
}

/**
 * Build one addressed `attachment.update` command. Only changed metadata is
 * sent with its matching expected value; setting primary true carries the
 * current primary-photo expectation atomically.
 */
export function buildAttachmentUpdateDraft(
  entityId: string,
  base: OfflineWriteAttachment,
  values: OfflineAttachmentUpdateValues,
  context: OfflineAttachmentUpdateContext = {}
): OfflineOperationDraft | null {
  const ownerId = requireNonEmpty(entityId, "entityId");
  const attachmentId = requireNonEmpty(base?.id ?? "", "attachmentId");
  if (base.kind !== "original") {
    throw new Error("thumbnails cannot be updated");
  }

  const desiredTitle = values.title === undefined ? base.title : String(values.title);
  let desiredType = base.type;
  if (values.type !== undefined) {
    const parsed = normalizeOfflineAttachmentType(values.type);
    if (!parsed) {
      throw new Error("attachmentType is invalid");
    }
    desiredType = parsed;
  }
  let desiredPrimary = values.primary === undefined ? Boolean(base.primary) : Boolean(values.primary);
  if (desiredType !== "photo") {
    desiredPrimary = false;
  }
  if (desiredPrimary && desiredType !== "photo") {
    throw new Error("primary requires a photo attachment");
  }

  const set: Record<string, unknown> = {};
  const expected: Record<string, unknown> = {};
  if (desiredTitle !== base.title) {
    set.title = desiredTitle;
    expected.title = base.title;
  }
  if (desiredType !== base.type) {
    set.type = desiredType;
    expected.type = base.type;
  }
  if (desiredPrimary !== Boolean(base.primary)) {
    set.primary = desiredPrimary;
    expected.primary = Boolean(base.primary);
  }
  if (Object.keys(set).length === 0) {
    return null;
  }

  const createId = context.createId ?? defaultCreateId;
  const payload: Record<string, unknown> = {
    entityId: ownerId,
    attachmentId,
    set,
    expected,
  };
  if (set.primary === true) {
    payload.expectedPrimaryPhotoId = context.currentPrimaryPhotoId ?? null;
  }

  return {
    commandId: context.commandId ?? createId(),
    type: "attachment.update",
    intent: payload,
    dependsOn: uniqueStrings(context.dependsOn),
    localEffect: {
      kind: "attachment.update",
      entityId: ownerId,
      attachmentId,
      set,
      expected,
    },
  };
}

export interface OfflineAttachmentDeleteContext extends OfflineAttachmentDraftOptions {
  expectedVersion?: string;
}

/** Build one `attachment.delete` command for a server-confirmed attachment. */
export function buildAttachmentDeleteDraft(
  entityId: string,
  attachment: Pick<OfflineWriteAttachment, "id" | "version"> | string,
  expectedVersion?: string,
  context: OfflineAttachmentDeleteContext = {}
): OfflineOperationDraft {
  const ownerId = requireNonEmpty(entityId, "entityId");
  const attachmentId =
    typeof attachment === "string"
      ? requireNonEmpty(attachment, "attachmentId")
      : requireNonEmpty(attachment.id, "attachmentId");
  const version = (
    expectedVersion ??
    context.expectedVersion ??
    (typeof attachment === "string" ? undefined : attachment.version) ??
    ""
  ).trim();
  if (!version) {
    throw new Error("expectedVersion is required");
  }
  const createId = context.createId ?? defaultCreateId;
  return {
    commandId: context.commandId ?? createId(),
    type: "attachment.delete",
    intent: {
      entityId: ownerId,
      attachmentId,
      expectedVersion: version,
    },
    dependsOn: uniqueStrings(context.dependsOn),
    localEffect: {
      kind: "attachment.delete",
      entityId: ownerId,
      attachmentId,
    },
  };
}

function operationEntityId(operation: Pick<StoredOfflineOperation, "localEffect" | "intent">): string | null {
  const effect = operation.localEffect;
  const intent = operation.intent;
  if (typeof effect.entityId === "string" && effect.entityId.length > 0) {
    return effect.entityId;
  }
  if (typeof effect.entity?.id === "string" && effect.entity.id.length > 0) {
    return effect.entity.id;
  }
  if (
    effect.kind === "entity.create" ||
    effect.kind === "entity.createFromTemplate" ||
    effect.kind === "entity.duplicate"
  ) {
    if (typeof effect.entityId === "string" && effect.entityId.length > 0) return effect.entityId;
    if (typeof effect.newEntityId === "string" && effect.newEntityId.length > 0) return effect.newEntityId;
  }
  if (typeof intent.entityId === "string" && intent.entityId.length > 0) {
    return intent.entityId;
  }
  if (typeof intent.newEntityId === "string" && intent.newEntityId.length > 0) {
    return intent.newEntityId;
  }
  return null;
}

function operationAttachmentId(operation: Pick<StoredOfflineOperation, "localEffect" | "intent">): string | null {
  const effect = operation.localEffect;
  const intent = operation.intent;
  const candidate = effect.attachment?.id ?? effect.attachmentId ?? intent.attachmentId;
  return typeof candidate === "string" && candidate.length > 0 ? candidate : null;
}

function isEntityCreation(operation: Pick<StoredOfflineOperation, "localEffect" | "type">): boolean {
  const kind = operation.localEffect.kind || operation.type;
  return kind === "entity.create" || kind === "entity.createFromTemplate" || kind === "entity.duplicate";
}

function operationCanChangePrimaryPhoto(operation: Pick<StoredOfflineOperation, "type" | "localEffect">): boolean {
  const effect = operation.localEffect;
  const kind = effect.kind || operation.type;
  if (kind === "attachment.createFile") {
    const type = normalizeOfflineAttachmentType(
      typeof effect.attachmentType === "string"
        ? effect.attachmentType
        : typeof effect.attachment?.type === "string"
          ? effect.attachment.type
          : null
    );
    return type === "photo" || Boolean(effect.primary);
  }
  if (kind === "attachment.update") {
    const keys = Object.keys(effect.set ?? {});
    return keys.includes("primary") || keys.includes("type");
  }
  if (kind === "attachment.delete") {
    return true;
  }
  return false;
}

export interface AttachmentDependencyRequest {
  entityId: string;
  attachmentId?: string | null;
  /** The new operation changes primary-photo selection. */
  primary?: boolean;
  /** The new operation changes photo type/primary metadata. */
  affectsPrimary?: boolean;
  localEffect?: Pick<OfflineLocalEffect, "kind" | "set" | "attachmentType" | "attachment">;
}

/**
 * Dependencies for an attachment command: a locally created parent entity must
 * be accepted first; edits/deletes of a local outgoing attachment wait for its
 * creation; and primary-photo changes wait for earlier photo changes on the
 * same entity. Independent attachments and entities stay unblocked.
 */
export function collectAttachmentDependencyCommandIds(
  operations: readonly StoredOfflineOperation[] | null | undefined,
  request: AttachmentDependencyRequest
): string[] {
  if (!operations || operations.length === 0) {
    return [];
  }
  const entityId = request.entityId;
  const attachmentId = request.attachmentId ?? null;
  const effectKind = request.localEffect?.kind;
  const setKeys = request.localEffect?.set ? Object.keys(request.localEffect.set) : [];
  const primaryChange =
    Boolean(request.primary) ||
    Boolean(request.affectsPrimary) ||
    (effectKind === "attachment.createFile" && request.localEffect?.attachmentType === "photo") ||
    (effectKind === "attachment.update" && (setKeys.includes("primary") || setKeys.includes("type")));
  const commandIds: string[] = [];
  for (const operation of operations) {
    if (operation.status === "accepted") {
      continue;
    }
    const kind = operation.localEffect.kind || operation.type;
    const opEntityId = operationEntityId(operation);
    const opAttachmentId = operationAttachmentId(operation);
    const isEntityDependency = isEntityCreation(operation) && opEntityId === entityId;
    const isSameAttachmentDependency =
      attachmentId !== null && kind.startsWith("attachment.") && opAttachmentId === attachmentId;
    const isPrimaryDependency =
      primaryChange &&
      opEntityId === entityId &&
      kind.startsWith("attachment.") &&
      operationCanChangePrimaryPhoto(operation);
    if (
      (isEntityDependency || isSameAttachmentDependency || isPrimaryDependency) &&
      !commandIds.includes(operation.commandId)
    ) {
      commandIds.push(operation.commandId);
    }
  }
  return commandIds;
}

/** True for a still-local attachment operation that can be dropped without a wire request. */
export function canDiscardUnsentAttachmentOperation(
  operation: Pick<StoredOfflineOperation, "status" | "inflight" | "resolvedWire" | "result">
): boolean {
  if (operation.status === "accepted" || operation.inflight) {
    return false;
  }
  if (operation.result) {
    return operation.result.status === "conflict" || operation.result.status === "rejected";
  }
  return operation.resolvedWire === null && (operation.status === "pending" || operation.status === "paused");
}

export function attachmentDraftTargetId(draft: OfflineOperationDraft): string | null {
  const candidate = draft.localEffect.attachment?.id ?? draft.localEffect.attachmentId ?? draft.intent.attachmentId;
  return typeof candidate === "string" && candidate.length > 0 ? candidate : null;
}

export function attachmentOperationTargetId(
  operation: Pick<OfflineQueuedOperation, "localEffect" | "intent">
): string | null {
  return operationAttachmentId(operation);
}
