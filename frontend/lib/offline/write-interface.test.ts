import { describe, expect, test, vi } from "vitest";
import { loadOfflineWriteExamples } from "../../test/support/offline-write-fixtures";
import {
  OFFLINE_COMMAND_TYPES,
  isOfflineCommandType,
  submitCollectionWrite,
  type OfflineWriteAvailability,
  type OfflineWriteClient,
} from "./write-interface";
import type { OfflineOperationDraft, SaveOfflineOperationResult } from "./write-queue";

const examples = loadOfflineWriteExamples();
const COLLECTION_A = examples.ids.collectionId!;

function availability(overrides: Partial<OfflineWriteAvailability> = {}): OfflineWriteAvailability {
  return {
    available: true,
    reason: null,
    writePrepared: true,
    saved: true,
    visible: true,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: examples.ids.principalId!,
      collectionId: COLLECTION_A,
    },
    writeBasis: {
      contractVersion: 1,
      stateRevision: examples.snapshot.write!.stateRevision,
      instanceEpoch: examples.snapshot.write!.instanceEpoch,
      membershipId: examples.snapshot.write!.membershipId,
    },
    writePausedReason: null,
    ...overrides,
  };
}

function draft(): OfflineOperationDraft {
  return {
    commandId: examples.ids.commandUpdateName!,
    type: "entity.update",
    intent: {
      entityId: examples.ids.itemDrill,
      scalars: { set: { name: "Cordless drill 18 V" }, expected: { name: "Cordless drill" } },
    },
    localEffect: { kind: "entity.update", entityId: examples.ids.itemDrill, set: { name: "Cordless drill 18 V" } },
  };
}

function mockClient(
  availabilityResult: OfflineWriteAvailability,
  saveResult: SaveOfflineOperationResult = { saved: false, reason: "transaction_failed" }
) {
  const checkWriteAvailability = vi.fn(async () => availabilityResult);
  const saveOperation = vi.fn(async () => saveResult);
  const client: OfflineWriteClient = { checkWriteAvailability, saveOperation };
  return { client, checkWriteAvailability, saveOperation };
}

describe("offline command type availability", () => {
  test("matches the closed operation matrix command set and rejects online-only actions", () => {
    expect(OFFLINE_COMMAND_TYPES).toHaveLength(22);
    for (const type of OFFLINE_COMMAND_TYPES) {
      expect(isOfflineCommandType(type)).toBe(true);
    }
    for (const fixtureCommand of Object.values(examples.commands)) {
      const command =
        (fixtureCommand as { command?: { type?: string } }).command ?? (fixtureCommand as { type?: string });
      if (typeof command.type === "string") {
        expect(isOfflineCommandType(command.type)).toBe(true);
      }
    }
    for (const onlineOnly of [
      "group.update",
      "entity.import",
      "action.wipeInventory",
      "notifier.update",
      "user.update",
      "attachment.import",
      "entity.upload",
    ]) {
      expect(isOfflineCommandType(onlineOnly)).toBe(false);
    }
  });
});

describe("single collection write path", () => {
  test("queues supported actions in a write-prepared collection without calling online REST", async () => {
    const availabilityResult = availability();
    const operation = { commandId: examples.ids.commandUpdateName! } as never;
    const { client, checkWriteAvailability, saveOperation } = mockClient(availabilityResult, {
      saved: true,
      operation,
    });
    const onlineFallback = vi.fn(async () => ({ status: 200 }));
    const result = await submitCollectionWrite(client, {
      collectionId: COLLECTION_A,
      draft: draft(),
      onlineFallback,
    });
    expect(result.kind).toBe("queued");
    expect(checkWriteAvailability).toHaveBeenCalledWith(COLLECTION_A, {
      type: "entity.update",
      dependsOn: undefined,
      membershipId: undefined,
      instanceEpoch: undefined,
    });
    expect(saveOperation).toHaveBeenCalledTimes(1);
    expect(onlineFallback).not.toHaveBeenCalled();
  });

  test("a local queue failure never falls through to REST for the same click", async () => {
    const { client, saveOperation } = mockClient(availability(), {
      saved: false,
      reason: "quota_exceeded",
    });
    const onlineFallback = vi.fn(async () => ({ status: 200 }));
    const result = await submitCollectionWrite(client, {
      collectionId: COLLECTION_A,
      draft: draft(),
      onlineFallback,
    });
    expect(result).toMatchObject({ kind: "failed", reason: "quota_exceeded" });
    expect(saveOperation).toHaveBeenCalledTimes(1);
    expect(onlineFallback).not.toHaveBeenCalled();
  });

  test("uses REST once for unsaved, read-only or online-only actions when no command path applies", async () => {
    for (const blocked of [
      availability({
        available: false,
        reason: "not_saved",
        writePrepared: false,
        saved: false,
        visible: false,
        writeBasis: null,
      }),
      availability({
        available: false,
        reason: "not_write_prepared",
        writePrepared: false,
        writeBasis: null,
      }),
      availability({
        available: false,
        reason: "unsupported_operation",
      }),
    ]) {
      const { client, saveOperation } = mockClient(blocked);
      const onlineFallback = vi.fn(async () => ({ status: 201 }));
      const result = await submitCollectionWrite(client, {
        collectionId: COLLECTION_A,
        draft: draft(),
        onlineFallback,
      });
      expect(result.kind).toBe("online");
      expect(saveOperation).not.toHaveBeenCalled();
      expect(onlineFallback).toHaveBeenCalledTimes(1);
    }
  });

  test("blocks hidden, incompatible, expired-session, membership and dependency states without REST fallback", async () => {
    for (const reason of [
      "hidden",
      "incompatible_server",
      "session_unverified",
      "membership_changed",
      "write_basis_mismatch",
      "dependency_missing",
      "dependency_blocked",
    ] as const) {
      const { client, saveOperation } = mockClient(availability({ available: false, reason, writePausedReason: null }));
      const onlineFallback = vi.fn(async () => ({ status: 200 }));
      const result = await submitCollectionWrite(client, {
        collectionId: COLLECTION_A,
        draft: draft(),
        onlineFallback,
      });
      expect(result).toMatchObject({ kind: "failed", reason });
      expect(saveOperation).not.toHaveBeenCalled();
      expect(onlineFallback).not.toHaveBeenCalled();
    }
  });

  test("reports not_open without a client and calls online fallback only when explicitly requested", async () => {
    const onlineFallback = vi.fn(async () => "online");
    const result = await submitCollectionWrite(null, {
      collectionId: COLLECTION_A,
      draft: draft(),
      onlineFallback,
    });
    expect(result).toMatchObject({ kind: "online", result: "online", availability: { reason: "not_open" } });
    expect(onlineFallback).toHaveBeenCalledTimes(1);

    const failed = await submitCollectionWrite(null, {
      collectionId: COLLECTION_A,
      draft: draft(),
    });
    expect(failed).toMatchObject({ kind: "failed", reason: "not_open" });
  });
});
