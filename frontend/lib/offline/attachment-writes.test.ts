import { describe, expect, test } from "vitest";
import { loadOfflineWriteExamples } from "../../test/support/offline-write-fixtures";
import {
  attachmentOperationTargetId,
  attachmentOutgoingFileInput,
  buildAttachmentCreateFileDraft,
  buildAttachmentCreateLinkDraft,
  buildAttachmentDeleteDraft,
  buildAttachmentUpdateDraft,
  canDiscardUnsentAttachmentOperation,
  collectAttachmentDependencyCommandIds,
  inferOfflineAttachmentTypeFromName,
  normalizeOfflineAttachmentMimeType,
  normalizeOfflineAttachmentType,
  safeOfflineExternalLinkUrl,
  sanitizeOfflineAttachmentName,
  sanitizeOfflineExternalAttachmentTitle,
  sha256Hex,
} from "./attachment-writes";
import type { OfflineWriteAttachment, OfflineWriteSnapshot, StoredOfflineOperation } from "./write-queue";

const examples = loadOfflineWriteExamples();
const ENTITY_ID = examples.ids.itemDrill!;
const NEW_ENTITY_ID = examples.ids.newEntityKeys!;
const FILE_ID = examples.ids.fileOfflineNote!;
const PHOTO_ID = examples.ids.attachmentPhoto!;

function operation(
  overrides: Partial<StoredOfflineOperation> & Pick<StoredOfflineOperation, "commandId" | "sequence" | "type">
): StoredOfflineOperation {
  return {
    operationVersion: 1,
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: examples.ids.principalId!,
      collectionId: examples.ids.collectionId!,
    },
    instanceId: "https://atlas.example.com",
    principalId: examples.ids.principalId!,
    collectionId: examples.ids.collectionId!,
    membershipId: examples.snapshot.write!.membershipId,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: overrides.type },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    ...overrides,
  } as StoredOfflineOperation;
}

function confirmedAttachment(overrides: Partial<OfflineWriteAttachment> = {}): OfflineWriteAttachment {
  return {
    id: PHOTO_ID,
    version: "ver_photo",
    kind: "original",
    type: "photo",
    primary: true,
    title: "drill.jpg",
    mimeType: "image/jpeg",
    sizeBytes: 123456,
    externalLink: false,
    url: null,
    ...overrides,
  };
}

describe("offline attachment helpers", () => {
  test("hashes the exact outgoing bytes and normalizes metadata", async () => {
    const note = await sha256Hex(new Blob(["hello"]));
    expect(note).toBe("2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824");
    expect(normalizeOfflineAttachmentMimeType(" Image/JPEG; charset=binary ")).toBe("image/jpeg");
    expect(normalizeOfflineAttachmentMimeType("")).toBe("application/octet-stream");
    expect(sanitizeOfflineAttachmentName("../../folder\\photo..jpg")).toBe("photojpg");
    expect(normalizeOfflineAttachmentType("Photo")).toBe("photo");
    expect(normalizeOfflineAttachmentType("thumbnail")).toBeNull();
    expect(inferOfflineAttachmentTypeFromName("manual.PDF")).toBe("attachment");
    expect(inferOfflineAttachmentTypeFromName("photo.webp")).toBe("photo");
  });

  test("accepts only safe HTTP(S) external links and strips query/fragment defaults", () => {
    expect(safeOfflineExternalLinkUrl(" https://example.com/docs?token=1#x ")).toBe(
      "https://example.com/docs?token=1#x"
    );
    expect(sanitizeOfflineExternalAttachmentTitle("https://user:pass@example.com/docs?token=1#x")).toBe("");
    expect(safeOfflineExternalLinkUrl("https://user:pass@example.com/docs")).toBeNull();
    expect(safeOfflineExternalLinkUrl("ftp://example.com/file")).toBeNull();
    expect(safeOfflineExternalLinkUrl("javascript:alert(1)")).toBeNull();
    expect(sanitizeOfflineExternalAttachmentTitle("https://example.com/docs?token=1#x")).toBe(
      "https://example.com/docs"
    );
  });
});

describe("offline attachment draft builders", () => {
  test("builds attachment.createFile with file metadata and a separate outgoing file", async () => {
    const sha256 = await sha256Hex(new Blob(["hello"]));
    const draft = buildAttachmentCreateFileDraft(
      {
        entityId: ENTITY_ID,
        attachmentId: FILE_ID,
        attachmentType: "attachment",
        title: "dir/offline-note.txt",
        primary: false,
        mimeType: "text/plain",
        sizeBytes: 5,
        sha256,
      },
      { commandId: "cmd-file", dependsOn: ["cmd-entity", "cmd-entity"] }
    );
    expect(draft.type).toBe("attachment.createFile");
    expect(draft.commandId).toBe("cmd-file");
    expect(draft.dependsOn).toEqual(["cmd-entity"]);
    expect(draft.intent).toEqual({
      attachmentId: FILE_ID,
      entityId: ENTITY_ID,
      attachmentType: "attachment",
      title: "offline-note.txt",
      primary: false,
      mimeType: "text/plain",
      sizeBytes: 5,
      sha256,
    });
    expect(draft.outgoingFileIds).toEqual([FILE_ID]);
    expect(draft.localEffect).toMatchObject({
      kind: "attachment.createFile",
      entityId: ENTITY_ID,
      attachmentId: FILE_ID,
      title: "offline-note.txt",
      attachment: {
        id: FILE_ID,
        kind: "original",
        type: "attachment",
        externalLink: false,
        url: null,
      },
    });
    const outgoing = attachmentOutgoingFileInput(draft, new Blob(["hello"], { type: "text/plain" }), "text/plain");
    expect(outgoing).toMatchObject({
      fileId: FILE_ID,
      mimeType: "text/plain",
      sizeBytes: 5,
      kind: "original",
      title: "offline-note.txt",
    });
  });

  test("builds a primary photo with its expected primary-photo precondition", () => {
    const draft = buildAttachmentCreateFileDraft({
      entityId: ENTITY_ID,
      attachmentId: "new-photo",
      attachmentType: "photo",
      title: "new.jpg",
      primary: true,
      mimeType: "image/jpeg",
      sizeBytes: 10,
      sha256: "a".repeat(64),
      expectedPrimaryPhotoId: PHOTO_ID,
    });
    expect(draft.intent).toMatchObject({ primary: true, expectedPrimaryPhotoId: PHOTO_ID });
    expect(draft.localEffect.attachment).toMatchObject({ primary: true, type: "photo" });
    expect(() =>
      buildAttachmentCreateFileDraft({
        entityId: ENTITY_ID,
        attachmentType: "attachment",
        title: "note.txt",
        primary: true,
        mimeType: "text/plain",
        sizeBytes: 1,
        sha256: "b".repeat(64),
      })
    ).toThrow(/primary requires a photo/);
  });

  test("builds attachment.createLink as metadata only with no outgoing bytes", () => {
    const draft = buildAttachmentCreateLinkDraft(
      {
        entityId: ENTITY_ID,
        attachmentId: "link-id",
        externalId: "https://example.com/manual?lang=ru",
        title: "",
        attachmentType: "manual",
      },
      { commandId: "cmd-link" }
    );
    expect(draft.type).toBe("attachment.createLink");
    expect(draft.outgoingFileIds).toBeUndefined();
    expect(draft.intent).toEqual({
      attachmentId: "link-id",
      entityId: ENTITY_ID,
      sourceType: "link",
      externalId: "https://example.com/manual?lang=ru",
      title: "https://example.com/manual",
      attachmentType: "manual",
    });
    expect(draft.localEffect.attachment).toMatchObject({
      id: "link-id",
      type: "manual",
      externalLink: true,
      mimeType: "link/url",
      sizeBytes: 0,
      url: "https://example.com/manual?lang=ru",
    });
  });

  test("builds addressed attachment.update and clears primary when type leaves photo", () => {
    const base = confirmedAttachment();
    expect(buildAttachmentUpdateDraft(ENTITY_ID, base, {})).toBeNull();
    const renamed = buildAttachmentUpdateDraft(ENTITY_ID, base, { title: "renamed.jpg" });
    expect(renamed?.intent).toEqual({
      entityId: ENTITY_ID,
      attachmentId: PHOTO_ID,
      set: { title: "renamed.jpg" },
      expected: { title: "drill.jpg" },
    });
    expect(renamed?.localEffect).toMatchObject({
      kind: "attachment.update",
      attachmentId: PHOTO_ID,
      set: { title: "renamed.jpg" },
    });

    const typeChange = buildAttachmentUpdateDraft(ENTITY_ID, base, { type: "attachment", primary: true });
    expect(typeChange?.intent).toEqual({
      entityId: ENTITY_ID,
      attachmentId: PHOTO_ID,
      set: { type: "attachment", primary: false },
      expected: { type: "photo", primary: true },
    });

    const second = confirmedAttachment({ id: "second", primary: false, title: "second.jpg" });
    const setPrimary = buildAttachmentUpdateDraft(
      ENTITY_ID,
      second,
      { primary: true },
      { currentPrimaryPhotoId: PHOTO_ID }
    );
    expect(setPrimary?.intent).toEqual({
      entityId: ENTITY_ID,
      attachmentId: "second",
      set: { primary: true },
      expected: { primary: false },
      expectedPrimaryPhotoId: PHOTO_ID,
    });
  });

  test("builds attachment.delete with the confirmed version", () => {
    const draft = buildAttachmentDeleteDraft(ENTITY_ID, confirmedAttachment(), undefined, { dependsOn: ["cmd"] });
    expect(draft.type).toBe("attachment.delete");
    expect(draft.intent).toEqual({
      entityId: ENTITY_ID,
      attachmentId: PHOTO_ID,
      expectedVersion: "ver_photo",
    });
    expect(draft.localEffect).toEqual({
      kind: "attachment.delete",
      entityId: ENTITY_ID,
      attachmentId: PHOTO_ID,
    });
    expect(draft.dependsOn).toEqual(["cmd"]);
    expect(() => buildAttachmentDeleteDraft(ENTITY_ID, { id: PHOTO_ID })).toThrow(/expectedVersion/);
  });

  test("collects only entity creation, same-attachment and primary-photo dependencies", () => {
    const entityCreate = operation({
      commandId: "cmd-create-entity",
      sequence: 1,
      type: "entity.create",
      intent: { entityId: NEW_ENTITY_ID },
      localEffect: { kind: "entity.create", entityId: NEW_ENTITY_ID },
    });
    const otherAttachment = operation({
      commandId: "cmd-other-attachment",
      sequence: 2,
      type: "attachment.createFile",
      intent: { entityId: NEW_ENTITY_ID, attachmentId: "other" },
      localEffect: {
        kind: "attachment.createFile",
        entityId: NEW_ENTITY_ID,
        attachmentId: "other",
        attachmentType: "attachment",
      },
    });
    const photoCreate = operation({
      commandId: "cmd-photo-create",
      sequence: 3,
      type: "attachment.createFile",
      intent: { entityId: NEW_ENTITY_ID, attachmentId: PHOTO_ID },
      localEffect: {
        kind: "attachment.createFile",
        entityId: NEW_ENTITY_ID,
        attachmentId: PHOTO_ID,
        attachmentType: "photo",
        primary: true,
      },
    });
    const acceptedPhoto = operation({
      commandId: "cmd-accepted-photo",
      sequence: 4,
      type: "attachment.update",
      status: "accepted",
      intent: { entityId: NEW_ENTITY_ID, attachmentId: PHOTO_ID },
      localEffect: {
        kind: "attachment.update",
        entityId: NEW_ENTITY_ID,
        attachmentId: PHOTO_ID,
        set: { primary: true },
      },
    });
    const operations = [entityCreate, otherAttachment, photoCreate, acceptedPhoto];

    expect(
      collectAttachmentDependencyCommandIds(operations, {
        entityId: NEW_ENTITY_ID,
        attachmentId: FILE_ID,
        localEffect: { kind: "attachment.createFile", attachmentType: "attachment" },
      })
    ).toEqual(["cmd-create-entity"]);

    expect(
      collectAttachmentDependencyCommandIds(operations, {
        entityId: NEW_ENTITY_ID,
        attachmentId: PHOTO_ID,
        localEffect: { kind: "attachment.update", set: { title: "renamed" } },
      })
    ).toEqual(["cmd-create-entity", "cmd-photo-create"]);

    expect(
      collectAttachmentDependencyCommandIds(operations, {
        entityId: NEW_ENTITY_ID,
        attachmentId: "third-photo",
        primary: true,
        localEffect: { kind: "attachment.createFile", attachmentType: "photo" },
      })
    ).toEqual(["cmd-create-entity", "cmd-photo-create"]);

    expect(
      collectAttachmentDependencyCommandIds([otherAttachment], {
        entityId: NEW_ENTITY_ID,
        attachmentId: FILE_ID,
        localEffect: { kind: "attachment.createFile", attachmentType: "attachment" },
      })
    ).toEqual([]);

    expect(
      collectAttachmentDependencyCommandIds(operations, {
        entityId: NEW_ENTITY_ID,
        attachmentId: FILE_ID,
        affectsPrimary: true,
        localEffect: { kind: "attachment.delete" },
      })
    ).toEqual(["cmd-create-entity", "cmd-photo-create"]);

    const snapshot = examples.snapshot as OfflineWriteSnapshot;
    expect(snapshot.entities.length).toBeGreaterThan(0);
    expect(
      attachmentOperationTargetId(
        operation({ commandId: "cmd", sequence: 1, type: "attachment.delete", intent: { attachmentId: FILE_ID } })
      )
    ).toBe(FILE_ID);
  });

  test("allows cancelling only operations that definitely never reached the server", () => {
    const unsent = operation({ commandId: "cmd-unsent", sequence: 1, type: "attachment.createFile" });
    expect(canDiscardUnsentAttachmentOperation(unsent)).toBe(true);
    expect(canDiscardUnsentAttachmentOperation({ ...unsent, resolvedWire: {} as never })).toBe(false);
    expect(
      canDiscardUnsentAttachmentOperation({
        ...unsent,
        inflight: { key: "cmd-unsent", ownerId: "tab", fence: 1, expiresAt: 1 },
      })
    ).toBe(false);
    expect(canDiscardUnsentAttachmentOperation({ ...unsent, status: "accepted" })).toBe(false);
    expect(
      canDiscardUnsentAttachmentOperation({
        ...unsent,
        resolvedWire: {} as never,
        result: { contractVersion: 1, commandId: "cmd-unsent", status: "rejected", code: "invalid_request" },
      })
    ).toBe(true);
    expect(
      canDiscardUnsentAttachmentOperation({
        ...unsent,
        resolvedWire: {} as never,
        status: "requires_review",
        result: { contractVersion: 1, commandId: "cmd-unsent", status: "outcome_unknown" },
      })
    ).toBe(false);
  });
});
