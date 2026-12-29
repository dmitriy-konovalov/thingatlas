import { ref } from "vue";
import { beforeEach, describe, expect, test, vi } from "vitest";
import { writePreparedSnapshotFixture } from "../test/support/offline-write-fixtures";
import type { OfflineWriteSnapshot } from "~~/lib/offline/write-queue";
import { useEntityEditWrite, type EntityWriteController } from "./use-entity-write";

const harness = vi.hoisted(() => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
  navigateTo: vi.fn(async () => undefined),
  offline: null as unknown,
}));

vi.mock("vue-i18n", () => ({
  useI18n: () => ({ t: (key: string) => key }),
}));
vi.mock("@/components/ui/sonner", () => ({ toast: harness.toast }));
vi.mock("./use-offline-mode", () => ({
  useOfflineMode: () => harness.offline,
}));
vi.mock("./use-preferences", () => ({
  useViewPreferences: () => ({ value: {} }),
}));

const snapshot = writePreparedSnapshotFixture();
const COLLECTION_ID = snapshot.collectionId;
const ENTITY_ID = snapshot.entities.find(entity => entity.name === "Cordless drill")!.id;

function offlineHarness() {
  return {
    state: ref(null),
    queueSummary: ref(null),
    activeCollectionId: ref<string | null>(COLLECTION_ID),
  };
}

function makeClient(view: OfflineWriteSnapshot | null = structuredClone(snapshot)) {
  return {
    view,
    getLocalView: vi.fn(async () =>
      view
        ? {
            active: true,
            generation: 1,
            saved: true,
            visible: true,
            writePrepared: true,
            compatibility: null,
            snapshotVersion: view.snapshotVersion,
            hiddenReason: null,
            snapshot: view,
            confirmedSnapshot: view,
            operations: [],
            overlays: [],
            counts: {
              pending: 0,
              paused: 0,
              conflict: 0,
              requiresReview: 0,
              totalOutstanding: 0,
              accepted: 0,
            },
          }
        : null
    ),
  };
}

function setupEditWrite() {
  harness.offline = offlineHarness();
  const client = makeClient();
  const markNoChanges = vi.fn();
  const saveDraft = vi.fn(async (...args: unknown[]) => {
    void args;
    return {
      kind: "queued" as const,
      saved: true as const,
      operation: { commandId: "command-1" },
    };
  });
  const trackOperations = vi.fn();
  const entityWrite = {
    offline: {
      getClient: () => client,
      isReadOnly: ref(false),
    },
    collectionId: ref<string | null>(COLLECTION_ID),
    localWriteMode: ref(true),
    saveDraft,
    trackOperations,
    markNoChanges,
  } as unknown as EntityWriteController;
  let values: (() => Record<string, unknown>) | null = null;
  let moveValues: (() => Record<string, unknown> | null) | null = null;
  const onPlacementRebased = vi.fn();
  const edit = useEntityEditWrite(entityWrite, {
    entityId: ENTITY_ID,
    failureMessageKey: "items.toast.failed_save",
    savedMessageKey: "items.toast.item_saved",
    values: () => values?.() as never,
    moveValues: () => moveValues?.() as never,
    onPlacementRebased,
    detailPath: id => `/item/${id}`,
  });
  return {
    edit,
    client,
    markNoChanges,
    saveDraft,
    trackOperations,
    onPlacementRebased,
    setValues(next: () => Record<string, unknown>) {
      values = next;
    },
    setMoveValues(next: () => Record<string, unknown> | null) {
      moveValues = next;
    },
  };
}

function entityFormValues(entityName?: string) {
  const entity = snapshot.entities.find(entry => entry.id === ENTITY_ID)!;
  const copy = structuredClone(entity) as unknown as Record<string, unknown>;
  copy.tagIds = [...entity.tagIds];
  copy.fields = entity.fields.map(field => ({ ...field }));
  if (entityName !== undefined) {
    copy.name = entityName;
  }
  return {
    scalars: copy,
    tagIds: entity.tagIds,
    fields: entity.fields,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubGlobal("navigateTo", harness.navigateTo);
});

describe("useEntityEditWrite saveLocalEdit outcomes", () => {
  test("closes an unchanged form to the detail page with its success toast", async () => {
    const { edit, markNoChanges, saveDraft, setValues } = setupEditWrite();
    setValues(() => entityFormValues());

    await expect(edit.saveLocalEdit(true)).resolves.toBe("no_changes");

    expect(markNoChanges).toHaveBeenCalledTimes(1);
    expect(saveDraft).not.toHaveBeenCalled();
    expect(harness.toast.success).toHaveBeenCalledWith("items.toast.item_saved");
    expect(harness.navigateTo).toHaveBeenCalledWith(`/item/${ENTITY_ID}`);
  });

  test("reports no changes explicitly when the form stays open", async () => {
    const { edit, markNoChanges, saveDraft, setValues } = setupEditWrite();
    setValues(() => entityFormValues());

    await expect(edit.saveLocalEdit(false)).resolves.toBe("no_changes");

    expect(markNoChanges).toHaveBeenCalledTimes(1);
    expect(saveDraft).not.toHaveBeenCalled();
    expect(harness.toast.info).toHaveBeenCalledWith("offline.entity_form.status_no_changes");
    expect(harness.navigateTo).not.toHaveBeenCalled();
  });

  test("saves real edits locally and closes the form with the local-save toast", async () => {
    const { edit, saveDraft, trackOperations, markNoChanges, setValues } = setupEditWrite();
    setValues(() => entityFormValues("Changed drill"));

    await expect(edit.saveLocalEdit(true)).resolves.toBe("saved");

    expect(markNoChanges).not.toHaveBeenCalled();
    expect(saveDraft).toHaveBeenCalledTimes(1);
    expect(saveDraft.mock.calls[0]![0]).toMatchObject({
      type: "entity.update",
      intent: { entityId: ENTITY_ID, scalars: { set: { name: "Changed drill" } } },
    });
    expect(trackOperations).toHaveBeenCalledWith(COLLECTION_ID, ["command-1"]);
    expect(harness.toast.success).toHaveBeenCalledWith("offline.entity_form.status_local");
    expect(harness.navigateTo).toHaveBeenCalledWith(`/item/${ENTITY_ID}`);
  });

  test("applies confirmed placement changes while the placement controls are untouched", async () => {
    const { edit, client, onPlacementRebased, setValues, setMoveValues } = setupEditWrite();
    const view = client.view!;
    const entity = view.entities.find(entry => entry.id === ENTITY_ID)!;
    const placement = () => ({
      parentId: entity.parentId ?? null,
      locationId: entity.locationId ?? null,
      entityTypeId: entity.entityTypeId ?? null,
      syncChildEntityLocations: Boolean(entity.syncChildEntityLocations),
    });
    setValues(() => entityFormValues());
    const initialPlacement = placement();
    setMoveValues(() => initialPlacement);
    await edit.captureBaseline();

    const nextParentId = "99999999-9999-4999-8999-999999999999";
    entity.parentId = nextParentId;
    entity.syncChildEntityLocations = true;
    await edit.captureBaseline();

    expect(onPlacementRebased).toHaveBeenCalledWith(
      {
        parentId: nextParentId,
        locationId: entity.locationId ?? null,
        entityTypeId: entity.entityTypeId ?? null,
        syncChildEntityLocations: true,
      },
      view
    );
  });

  test("returns failed when the local baseline is unavailable", async () => {
    const { edit, client, saveDraft, setValues } = setupEditWrite();
    client.getLocalView.mockResolvedValue(null as never);
    setValues(() => entityFormValues());

    await expect(edit.saveLocalEdit(true)).resolves.toBe("failed");

    expect(saveDraft).not.toHaveBeenCalled();
    expect(harness.toast.error).toHaveBeenCalledWith("items.toast.failed_save");
    expect(harness.navigateTo).not.toHaveBeenCalled();
  });
});
