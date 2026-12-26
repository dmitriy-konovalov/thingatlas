interface ApiFailureLike {
  error?: unknown;
  data?: unknown;
}

function errorDetail(data: unknown): string {
  if (typeof data !== "object" || data === null || !("error" in data)) {
    return "";
  }
  const detail = (data as { error?: unknown }).error;
  return typeof detail === "string" ? detail.trim() : "";
}

/**
 * Format a localized API failure toast from a typed request result. The
 * wrapper's `error` field is a boolean, so only a string `data.error` from
 * the server response may be appended to the localized prefix.
 */
export function apiFailureMessage(t: (key: string) => string, result: ApiFailureLike): string {
  const prefix = t("errors.api_failure").trimEnd();
  const detail = errorDetail(result.data);
  if (detail) {
    return prefix ? `${prefix} ${detail}` : detail;
  }
  return prefix.replace(/[:：]\s*$/u, "");
}
