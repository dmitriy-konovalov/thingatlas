export type InvitationJoinAction = { kind: "hosted-continue"; path: string } | { kind: "local-accept"; token: string };

export function invitationTokenFromInput(rawInput: string): string | null {
  const raw = rawInput.trim();
  if (!raw) {
    return null;
  }

  let token = raw;
  if (raw.includes("?")) {
    const query = new URLSearchParams(raw.slice(raw.indexOf("?") + 1));
    token = query.get("token")?.trim() ?? "";
  }

  return token.length === 26 ? token : null;
}

/**
 * Hosted invitations must use the browser-bound continuation flow so the
 * recipient goes through the cabinet and fresh OIDC claims before acceptance.
 * Self-hosted installations keep the legacy token-only join dialog.
 */
export function resolveInvitationJoin(inviteCode: string, isCloud: boolean): InvitationJoinAction | null {
  const token = invitationTokenFromInput(inviteCode);
  if (!token) {
    return null;
  }
  if (isCloud) {
    return {
      kind: "hosted-continue",
      path: `/api/v1/groups/invitations/continue?token=${encodeURIComponent(token)}`,
    };
  }
  return { kind: "local-accept", token };
}
