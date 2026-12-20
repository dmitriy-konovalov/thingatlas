import { BaseAPI, route } from "../base";
import { clearMembershipRemovalIdempotencyKey, membershipRemovalIdempotencyKey } from "../idempotency";
import type {
  CurrenciesCurrency,
  Group,
  GroupAcceptInvitationResponse,
  GroupClosureResponse,
  GroupDeletionConfirmation,
  GroupInvitation,
  GroupInvitationCreate,
  GroupNotificationSettings,
  GroupUpdate,
  UserSummary,
} from "../types/data-contracts";

const TERMINAL_MEMBER_REMOVAL_STATUSES = new Set([400, 404, 409]);

function isTerminalMemberRemoval(status: number): boolean {
  return (status >= 200 && status < 300) || TERMINAL_MEMBER_REMOVAL_STATUSES.has(status);
}

export class GroupApi extends BaseAPI {
  /**
   * Create a new invitation for the current group.
   */
  createInvitation(data: GroupInvitationCreate) {
    return this.http.post<GroupInvitationCreate, GroupInvitation>({
      url: route("/groups/invitations"),
      body: data,
    });
  }

  /**
   * Accept an invitation.
   */
  acceptInvitation(id: string) {
    return this.http.post<null, GroupAcceptInvitationResponse>({
      url: route(`/groups/invitations/${id}`),
    });
  }

  /**
   * Accept an addressed invitation bound to the current hosted session.
   * The OIDC callback for the original invitation must have supplied fresh
   * claims before this call.
   */
  acceptInvitationById(id: string) {
    return this.http.post<null, GroupAcceptInvitationResponse>({
      url: route(`/groups/invitations/${id}/accept`),
    });
  }

  /**
   * Explicitly confirm an operator-prepared collection for the current
   * hosted identity. Opening the preparation link or signing in alone does
   * not call this endpoint.
   */
  confirmPreparation(id: string) {
    return this.http.post<null, GroupAcceptInvitationResponse>({
      url: route(`/groups/invitations/${id}/confirm`),
    });
  }

  /**
   * Get all invitations for the current group.
   */
  getInvitations() {
    return this.http.get<GroupInvitation[]>({
      url: route("/groups/invitations"),
    });
  }

  /**
   * Delete an invitation by ID.
   */
  deleteInvitation(id: string) {
    return this.http.delete<void>({
      url: route(`/groups/invitations/${id}`),
    });
  }

  /**
   * Get all members of the current (or specified) group.
   */
  getMembers(groupId?: string) {
    const headers = groupId
      ? {
          "X-Tenant": groupId,
        }
      : undefined;
    return this.http.get<UserSummary[]>({
      url: route(`/groups/members`),
      headers,
    });
  }

  /**
   * Remove a user from the current (or specified) group.
   *
   * The request carries an idempotency key scoped to the collection and member
   * so an uncertain failure (network error, timeout, throttling, auth, or 5xx)
   * can be retried safely, even after a reload. A terminal answer (successful
   * dispatch, or an ordinary application rejection) clears the key.
   * Self-hosted servers ignore the header, so this stays optional there.
   */
  async removeMember(userId: string, groupId?: string) {
    const tenantId = groupId?.trim() || "";
    const idempotencyKey = membershipRemovalIdempotencyKey(tenantId, userId);
    const headers: Record<string, string> = {
      "Idempotency-Key": idempotencyKey,
    };

    if (tenantId) {
      headers["X-Tenant"] = tenantId;
    }

    const response = await this.http.delete<void>({
      url: route(`/groups/members/${userId}`),
      headers,
    });

    // 400/404/409 and any 2xx are terminal: the server applied the removal or
    // knows it cannot. Auth failures, timeouts, throttling, and 5xx may follow
    // an earlier ambiguous attempt, so they keep the key for a safe retry.
    if (isTerminalMemberRemoval(response.status)) {
      clearMembershipRemovalIdempotencyKey(tenantId, userId, idempotencyKey);
    }

    return response;
  }

  /**
   * Update group name and currency.
   */
  update(data: GroupUpdate, groupId?: string) {
    const headers = groupId
      ? {
          "X-Tenant": groupId,
        }
      : undefined;
    return this.http.put<GroupUpdate, Group>({
      url: route(`/groups`),
      headers,
      body: data,
    });
  }

  /**
   * Close the current collection or the one identified by groupId. The owner's
   * confirmation starts the export window; repeating it keeps the same
   * deadline.
   */
  close(groupId?: string) {
    return this.http.post<null, GroupClosureResponse>({
      url: route("/groups/closure"),
      headers: groupId ? { "X-Tenant": groupId } : undefined,
    });
  }

  /**
   * Cancel an open collection closure before its export window ends.
   */
  cancelClosure(groupId?: string) {
    return this.http.delete<GroupClosureResponse>({
      url: route("/groups/closure"),
      headers: groupId ? { "X-Tenant": groupId } : undefined,
    });
  }

  /**
   * Give up the rest of the export window and schedule the final deletion.
   * This is irreversible.
   */
  confirmDeletion(groupId?: string) {
    return this.http.post<null, GroupDeletionConfirmation>({
      url: route("/groups/deletion-confirmation"),
      headers: groupId ? { "X-Tenant": groupId } : undefined,
    });
  }

  /**
   * Read the hosted collection's managed notification setting. Only the
   * collection owner with ordinary access may call this.
   */
  getNotificationSettings(groupId?: string) {
    return this.http.get<GroupNotificationSettings>({
      url: route("/groups/notifications"),
      headers: groupId ? { "X-Tenant": groupId } : undefined,
    });
  }

  /**
   * Enable or disable the hosted morning maintenance email summary for one
   * collection. The setting is stored per collection and never accepts custom
   * recipients or URLs.
   */
  updateNotificationSettings(data: GroupNotificationSettings, groupId?: string) {
    return this.http.put<GroupNotificationSettings, GroupNotificationSettings>({
      url: route("/groups/notifications"),
      headers: groupId ? { "X-Tenant": groupId } : undefined,
      body: data,
    });
  }

  /**
   * Get a group by ID, if no ID is provided, get the current group.
   */
  get(groupId?: string) {
    const headers = groupId
      ? {
          "X-Tenant": groupId,
        }
      : undefined;
    return this.http.get<Group>({
      url: route(`/groups`),
      headers,
    });
  }

  /**
   * Get all groups the user is a member of.
   */
  getAll() {
    return this.http.get<Group[]>({
      url: route("/groups/all"),
    });
  }

  /**
   * Create a new group with the given name.
   */
  create(name: string) {
    return this.http.post<
      {
        name: string;
      },
      Group
    >({
      url: route("/groups"),
      body: { name },
    });
  }

  /**
   * Delete a group by ID, if no ID is provided, delete the current group.
   */
  delete(groupId?: string) {
    const headers = groupId
      ? {
          "X-Tenant": groupId,
        }
      : undefined;
    return this.http.delete<void>({
      url: route(`/groups`),
      headers,
    });
  }

  /**
   * Get all currencies.
   */
  currencies() {
    return this.http.get<CurrenciesCurrency[]>({
      url: route("/currencies"),
    });
  }
}
