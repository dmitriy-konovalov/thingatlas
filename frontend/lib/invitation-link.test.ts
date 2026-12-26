import { describe, expect, test } from "vitest";
import { invitationTokenFromInput, resolveInvitationJoin } from "./invitation-link";

const token = "EVJZDDQMMU4KQP6AC4UVNZI4J4";

describe("resolveInvitationJoin", () => {
  test("routes a hosted token or invitation link through the continuation flow", () => {
    expect(resolveInvitationJoin(token, true)).toEqual({
      kind: "hosted-continue",
      path: `/api/v1/groups/invitations/continue?token=${token}`,
    });
    expect(resolveInvitationJoin(`https://app.thingatlas.ru?token=${token}`, true)).toEqual({
      kind: "hosted-continue",
      path: `/api/v1/groups/invitations/continue?token=${token}`,
    });
  });

  test("keeps the legacy token-only acceptance for self-hosted installations", () => {
    expect(resolveInvitationJoin(`  https://inventory.example.test?token=${token}  `, false)).toEqual({
      kind: "local-accept",
      token,
    });
  });

  test("rejects missing or malformed invitation input", () => {
    expect(resolveInvitationJoin("", true)).toBeNull();
    expect(resolveInvitationJoin("short", true)).toBeNull();
    expect(resolveInvitationJoin("https://app.thingatlas.ru?invite=missing", true)).toBeNull();
    expect(invitationTokenFromInput(`https://app.thingatlas.ru?token=${token}`)).toBe(token);
  });
});
