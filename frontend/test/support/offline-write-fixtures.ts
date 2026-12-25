import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import type {
  OfflineCommandEnvelope,
  OfflineCommandResult,
  OfflineQueuedOperation,
  OfflineWriteSnapshot,
} from "../../lib/offline/write-queue";

export interface OfflineWriteFileFixture {
  contentBase64: string;
  sizeBytes: number;
  sha256: string;
  mimeType: string;
}

export interface OfflineWriteErrorFixture {
  error: string;
  code: string;
}

export interface OfflineWriteDependencyResolutionFixture {
  description?: string;
  dependencyCommandId: string;
  dependencyResult: string;
  localOperation: OfflineQueuedOperation;
  resolvedWire: OfflineCommandEnvelope;
}

export interface OfflineWriteContractExamples {
  contractVersion: number;
  description: string;
  ids: Record<string, string>;
  snapshot: OfflineWriteSnapshot;
  fileFixtures: Record<string, OfflineWriteFileFixture>;
  commands: Record<string, Record<string, unknown>>;
  results: Record<string, OfflineCommandResult>;
  httpErrors: Record<string, OfflineWriteErrorFixture>;
  queueStateExamples: Array<Record<string, unknown>>;
  dependencyResolution: OfflineWriteDependencyResolutionFixture;
}

const fixtureUrl = new URL("../../../docs/contracts/offline-write-v1.examples.json", import.meta.url);

let cachedExamples: OfflineWriteContractExamples | null = null;

/**
 * Load the shared offline write contract examples used by both server and
 * client tests. Each call returns an independent copy so tests can mutate it.
 */
export function loadOfflineWriteExamples(): OfflineWriteContractExamples {
  if (!cachedExamples) {
    cachedExamples = JSON.parse(readFileSync(fileURLToPath(fixtureUrl), "utf8")) as OfflineWriteContractExamples;
  }
  return structuredClone(cachedExamples);
}

/** Shared minimal write-prepared snapshot from the contract fixture set. */
export function writePreparedSnapshotFixture(): OfflineWriteSnapshot {
  return loadOfflineWriteExamples().snapshot;
}

/** Shared result fixture by name from `results`. */
export function offlineWriteResultFixture(name: string): OfflineCommandResult {
  const result = loadOfflineWriteExamples().results[name];
  if (!result) {
    throw new Error(`unknown offline write result fixture: ${name}`);
  }
  return result;
}
