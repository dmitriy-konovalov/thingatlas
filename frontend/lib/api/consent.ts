/**
 * The hosted core answers a working API call with one of these machine codes
 * until the user repeats personal-data consent in the cabinet. The refusal
 * keeps the ordinary error envelope and carries the cabinet screen in a
 * response header.
 */
const CONSENT_CODES = new Set(["personal_data_consent_required", "personal_data_consent_unavailable"]);

/**
 * Returns the cabinet screen to open when the response is the hosted consent
 * gate. Anything else, including a malformed or non-HTTPS address, is ignored
 * so a broken answer cannot redirect the browser elsewhere.
 */
export function personalDataConsentRedirect(body: unknown, consentUrlHeader: string | null): string | null {
  if (typeof body !== "object" || body === null) {
    return null;
  }

  const record = body as { code?: unknown };
  if (typeof record.code !== "string" || !CONSENT_CODES.has(record.code)) {
    return null;
  }
  if (!consentUrlHeader || !consentUrlHeader.startsWith("https://")) {
    return null;
  }

  return consentUrlHeader;
}
