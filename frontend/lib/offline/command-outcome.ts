import type { FinalRefusalCode, TemporaryRefusalCode } from "./types";
import {
  isAcceptedResult,
  validateCommandResult,
  type OfflineCommandResult,
  type OfflineOperationError,
} from "./write-queue";

const TEMPORARY_REFUSAL_CODES = new Set<TemporaryRefusalCode>([
  "personal_data_consent_required",
  "personal_data_consent_unavailable",
  "collection_suspended",
]);

export type OfflineCommandSendOutcome =
  | { kind: "result"; result: OfflineCommandResult }
  | { kind: "session_unverified" }
  | { kind: "temporary_refusal"; code: TemporaryRefusalCode }
  | { kind: "final_refusal"; code: FinalRefusalCode }
  | { kind: "retryable"; error: OfflineOperationError }
  | { kind: "cancelled" };

function isJsonRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function errorCodeFromBody(body: unknown): string | null {
  return isJsonRecord(body) && typeof body.code === "string" && body.code.length > 0 ? body.code : null;
}

function errorReasonFromBody(body: unknown): string | null {
  return isJsonRecord(body) && typeof body.reason === "string" ? body.reason : null;
}

function retryAfterHeader(response: Response): string | null {
  return response.headers.get("Retry-After");
}

function retryableError(
  code: string,
  response: Response,
  body: unknown,
  reason?: string | null
): OfflineOperationError {
  const bodyReason = errorReasonFromBody(body);
  const retryAfter = retryAfterHeader(response);
  return {
    code,
    ...(reason !== undefined || bodyReason !== null ? { reason: reason ?? bodyReason } : {}),
    status: response.status,
    ...(retryAfter !== null ? { retryAfter } : {}),
  };
}

/**
 * Parse a `Retry-After` header value into a delay in milliseconds. Both the
 * delay-seconds and HTTP-date forms from RFC 9110 are accepted; invalid values
 * return null so the exponential backoff applies instead.
 */
export function parseRetryAfterMs(value: string | null | undefined, nowMs: number): number | null {
  if (value === null || value === undefined) {
    return null;
  }
  const trimmed = value.trim();
  if (trimmed.length === 0) {
    return null;
  }
  if (/^\d+$/.test(trimmed)) {
    const seconds = Number(trimmed);
    return Number.isFinite(seconds) ? Math.max(0, seconds * 1000) : null;
  }
  const dateMs = Date.parse(trimmed);
  if (Number.isNaN(dateMs)) {
    return null;
  }
  return Math.max(0, dateMs - nowMs);
}

export interface OfflineRetryBackoffOptions {
  baseDelayMs?: number;
  maxDelayMs?: number;
}

export const DEFAULT_RETRY_BASE_DELAY_MS = 1_000;
export const DEFAULT_RETRY_MAX_DELAY_MS = 30_000;

/**
 * Compute the delay before the next automatic attempt. A valid `Retry-After`
 * value always wins; otherwise exponential backoff grows with the consecutive
 * failure count for this command in the current foreground session.
 */
export function computeRetryDelayMs(
  error: Pick<OfflineOperationError, "retryAfter">,
  consecutiveFailures: number,
  options: OfflineRetryBackoffOptions = {},
  nowMs: number = Date.now()
): number {
  const fromHeader = parseRetryAfterMs(error.retryAfter, nowMs);
  if (fromHeader !== null) {
    return fromHeader;
  }
  const base = Math.max(1, options.baseDelayMs ?? DEFAULT_RETRY_BASE_DELAY_MS);
  const max = Math.max(base, options.maxDelayMs ?? DEFAULT_RETRY_MAX_DELAY_MS);
  const exponent = Math.max(0, Math.min(30, consecutiveFailures - 1));
  return Math.min(max, base * 2 ** exponent);
}

/**
 * Classify one offline command HTTP response into a typed send outcome.
 * Availability and access are always confirmed by the server body/status; a
 * network event alone never produces an accepted result.
 */
export async function classifyCommandResponse(
  response: Response,
  commandId: string
): Promise<OfflineCommandSendOutcome> {
  let text: string | null;
  try {
    text = await response.text();
  } catch {
    // An unreadable/truncated body is treated as an unparsed response; it
    // never upgrades a 403 into a final refusal that would delete local data.
    text = null;
  }

  let body: unknown = null;
  let parsed = false;
  if (text !== null && text.length > 0) {
    try {
      body = JSON.parse(text);
      parsed = true;
    } catch {
      parsed = false;
    }
  }

  if (
    parsed &&
    validateCommandResult(body) &&
    body.commandId === commandId &&
    (response.ok || response.status === 409 || response.status === 400 || response.status === 422)
  ) {
    return { kind: "result", result: body };
  }

  if (response.status === 401) {
    return { kind: "session_unverified" };
  }

  const code = parsed ? errorCodeFromBody(body) : null;

  if (response.status === 403) {
    if (code !== null && TEMPORARY_REFUSAL_CODES.has(code as TemporaryRefusalCode)) {
      return { kind: "temporary_refusal", code: code as TemporaryRefusalCode };
    }
    if (code === "collection_access_lost") {
      return { kind: "final_refusal", code };
    }
    return { kind: "retryable", error: retryableError(code ?? "unlisted_forbidden_outcome", response, body) };
  }

  if (response.status === 400 || response.status === 422 || response.status === 413) {
    if (response.status === 413 && code === "invalid_request") {
      return {
        kind: "result",
        result: {
          contractVersion: 1,
          commandId,
          status: "rejected",
          code: "invalid_request",
          reason: errorReasonFromBody(body) ?? "upload_too_large",
        },
      };
    }
    if (code === "invalid_request" || code === "unsupported_contract") {
      return {
        kind: "result",
        result: {
          contractVersion: 1,
          commandId,
          status: "rejected",
          code,
          ...(errorReasonFromBody(body) !== null ? { reason: errorReasonFromBody(body)! } : {}),
        },
      };
    }
    return { kind: "retryable", error: retryableError(code ?? "unlisted_client_error", response, body) };
  }

  if (response.status === 429) {
    return { kind: "retryable", error: retryableError("rate_limited", response, body) };
  }

  if (response.status === 503 && code === "write_paused") {
    return { kind: "retryable", error: retryableError("write_paused", response, body) };
  }

  if (response.status >= 500 && response.status <= 599) {
    return {
      kind: "retryable",
      error: retryableError(code ?? "server_unavailable", response, body),
    };
  }

  if (response.status === 200 || response.status === 204) {
    // A 200 without a valid result envelope is a truncated/malformed response
    // and is retried with the same command ID/content.
    return {
      kind: "retryable",
      error: {
        code: "malformed_response",
        status: response.status,
        retryAfter: retryAfterHeader(response),
      },
    };
  }

  return {
    kind: "retryable",
    error: retryableError(code ?? "unlisted_status", response, body),
  };
}

/** True when the classified result is a server acceptance. */
export function isAcceptedSendOutcome(outcome: OfflineCommandSendOutcome): boolean {
  return outcome.kind === "result" && isAcceptedResult(outcome.result);
}
