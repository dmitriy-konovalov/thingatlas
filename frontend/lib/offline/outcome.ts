import { validateSnapshot } from "./snapshot-validation";
import type { SnapshotOutcome, TemporaryRefusalCode } from "./types";

const TEMPORARY_REFUSAL_CODES = new Set<TemporaryRefusalCode>([
  "personal_data_consent_required",
  "personal_data_consent_unavailable",
  "collection_suspended",
]);

export type OfflineFailureOutcome = Exclude<SnapshotOutcome, { kind: "confirmed" }>;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Read the optional machine-readable code from an offline route error body. */
export async function readOfflineErrorCode(response: Response): Promise<string | null> {
  try {
    const text = await response.text();
    if (text.length === 0) {
      return null;
    }
    const body: unknown = JSON.parse(text);
    if (!isRecord(body) || typeof body.code !== "string") {
      return null;
    }
    return body.code;
  } catch {
    return null;
  }
}

/** Classify a non-success offline response into its typed contract outcome. */
export async function classifyOfflineFailure(response: Response): Promise<OfflineFailureOutcome> {
  if (response.status === 401) {
    return { kind: "session_unverified" };
  }

  if (response.status === 403) {
    const code = await readOfflineErrorCode(response);
    if (code !== null && TEMPORARY_REFUSAL_CODES.has(code as TemporaryRefusalCode)) {
      return { kind: "temporary_refusal", code: code as TemporaryRefusalCode };
    }
    if (code === "collection_access_lost") {
      return { kind: "final_refusal", code };
    }
    return { kind: "unknown", reason: "unlisted_forbidden_outcome", status: response.status };
  }

  if (response.status === 400 || response.status === 422) {
    const code = await readOfflineErrorCode(response);
    if (code === "invalid_request") {
      return { kind: "invalid_request" };
    }
    return { kind: "unknown", reason: "unlisted_client_error", status: response.status };
  }

  if (response.status === 429) {
    return {
      kind: "unknown",
      reason: "rate_limited",
      status: response.status,
      retryAfter: response.headers.get("Retry-After"),
    };
  }

  if (response.status >= 500 && response.status <= 599) {
    return { kind: "unknown", reason: "server_unavailable", status: response.status };
  }

  return { kind: "unknown", reason: "unlisted_status", status: response.status };
}

/**
 * Classify one snapshot response into exactly one typed outcome from the
 * offline contract. Only a complete, valid 200 response is a confirmation.
 */
export async function classifySnapshotResponse(
  response: Response,
  expectedCollectionId: string
): Promise<SnapshotOutcome> {
  if (response.status === 200) {
    let body: unknown;
    try {
      body = JSON.parse(await response.text());
    } catch {
      return { kind: "unknown", reason: "invalid_snapshot_body", status: response.status };
    }

    try {
      const snapshot = validateSnapshot(body, expectedCollectionId);
      return {
        kind: "confirmed",
        snapshot,
        historyAvailable: isRecord(body) && Object.hasOwn(body, "history"),
      };
    } catch (error) {
      const reason = error instanceof Error ? error.message : "invalid_snapshot";
      return { kind: "unknown", reason, status: response.status };
    }
  }

  return classifyOfflineFailure(response);
}
