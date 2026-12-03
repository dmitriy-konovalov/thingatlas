import { describe, expect, it } from "vitest";
import { isOwnerInvitationToken, ownerInvitationHomePath, readOwnerInvitationTokenFromHash } from "./owner-invitation";

const TOKEN = "owner_ABCDEFGHIJKLMNOPQRSTUVWXYZ";

describe("owner invitation helpers", () => {
  it("accepts only the owner_<26 base32 chars> shape", () => {
    expect(isOwnerInvitationToken(TOKEN)).toBe(true);
    expect(isOwnerInvitationToken("ABCDEFGHIJKLMNOPQRSTUVWXYZ")).toBe(false);
    expect(isOwnerInvitationToken("owner_short")).toBe(false);
    expect(isOwnerInvitationToken(`owner_${"A".repeat(27)}`)).toBe(false);
  });

  it("reads the token from the fragment and rejects other fragments", () => {
    expect(readOwnerInvitationTokenFromHash(`#owner-invitation=${TOKEN}`)).toBe(TOKEN);
    expect(readOwnerInvitationTokenFromHash(`#something-else=${TOKEN}`)).toBeNull();
    expect(readOwnerInvitationTokenFromHash("#owner-invitation=not-a-token")).toBeNull();
  });

  it("builds an authenticated hand-off URL without a query string", () => {
    const path = ownerInvitationHomePath(TOKEN);
    expect(path).toBe(`/home#owner-invitation=${TOKEN}`);
    expect(path).not.toContain("?");
  });
});
