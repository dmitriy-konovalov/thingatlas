import { describe, expect, it } from "vitest";
import { personalDataConsentRedirect } from "./consent";

const consentUrl = "https://portal.example.test/consent/personal-data";

describe("hosted personal-data consent redirect", () => {
  it("returns the cabinet screen for a required or unavailable gate", () => {
    for (const code of ["personal_data_consent_required", "personal_data_consent_unavailable"]) {
      expect(personalDataConsentRedirect({ code }, consentUrl)).toBe(consentUrl);
    }
  });

  it("ignores another API error", () => {
    expect(
      personalDataConsentRedirect({ error: "user does not have access to the requested tenant" }, consentUrl)
    ).toBeNull();
    expect(personalDataConsentRedirect({ error: "Forbidden", code: "something_else" }, consentUrl)).toBeNull();
  });

  it("ignores a missing or unsafe address", () => {
    expect(personalDataConsentRedirect({ code: "personal_data_consent_required" }, null)).toBeNull();
    expect(
      personalDataConsentRedirect(
        { code: "personal_data_consent_required" },
        "http://portal.example.test/consent/personal-data"
      )
    ).toBeNull();
    expect(
      personalDataConsentRedirect({ code: "personal_data_consent_required" }, "/consent/personal-data")
    ).toBeNull();
  });

  it("ignores a body that is not an object", () => {
    expect(personalDataConsentRedirect(null, consentUrl)).toBeNull();
    expect(personalDataConsentRedirect("required", consentUrl)).toBeNull();
  });
});
