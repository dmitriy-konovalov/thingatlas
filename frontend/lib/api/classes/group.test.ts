import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { RequestArgs, Requests, TResponse } from "../../requests/requests";
import { GroupApi } from "./group";

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

function response(status: number): TResponse<void> {
  return {
    status,
    error: status >= 400,
    data: undefined as unknown as void,
    response: new Response(null, { status }),
  };
}

function createApi() {
  const deleteMock = vi.fn<(args: RequestArgs<unknown>) => Promise<TResponse<void>>>();
  deleteMock.mockImplementation(async () => response(204));

  const api = new GroupApi({ delete: deleteMock } as unknown as Requests);

  return { api, deleteMock };
}

function callArgs(deleteMock: ReturnType<typeof createApi>["deleteMock"], index: number) {
  return deleteMock.mock.calls[index]?.[0];
}

function callKey(deleteMock: ReturnType<typeof createApi>["deleteMock"], index: number) {
  return callArgs(deleteMock, index)?.headers?.["Idempotency-Key"];
}

function memoryStorage(): Storage {
  const data = new Map<string, string>();

  return {
    get length() {
      return data.size;
    },
    clear() {
      data.clear();
    },
    getItem(key: string) {
      return data.get(key) ?? null;
    },
    key(index: number) {
      return Array.from(data.keys())[index] ?? null;
    },
    removeItem(key: string) {
      data.delete(key);
    },
    setItem(key: string, value: string) {
      data.set(key, String(value));
    },
  };
}

describe("GroupApi.removeMember idempotency", () => {
  beforeEach(() => {
    vi.stubGlobal("localStorage", memoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test("sends a UUID Idempotency-Key scoped to the request tenant", async () => {
    const { api, deleteMock } = createApi();

    await api.removeMember("member-tenant", "collection-tenant");

    expect(callKey(deleteMock, 0)).toMatch(UUID_V4);
    expect(callArgs(deleteMock, 0)?.headers?.["X-Tenant"]).toBe("collection-tenant");
    expect(callArgs(deleteMock, 0)?.url).toContain("/groups/members/member-tenant");
  });

  test("retries an uncertain failure with the same key and uses a fresh key after success", async () => {
    const { api, deleteMock } = createApi();

    deleteMock.mockResolvedValueOnce(response(503));
    await api.removeMember("member-retry", "collection-retry");

    deleteMock.mockResolvedValueOnce(response(503));
    await api.removeMember("member-retry", "collection-retry");

    deleteMock.mockResolvedValueOnce(response(204));
    await api.removeMember("member-retry", "collection-retry");

    deleteMock.mockResolvedValueOnce(response(204));
    await api.removeMember("member-retry", "collection-retry");

    const first = callKey(deleteMock, 0);
    expect(callKey(deleteMock, 1)).toBe(first);
    expect(callKey(deleteMock, 2)).toBe(first);
    expect(callKey(deleteMock, 3)).not.toBe(first);
  });

  test("keeps the key when the network fails before a response", async () => {
    const { api, deleteMock } = createApi();

    deleteMock.mockRejectedValueOnce(new Error("network down"));
    await expect(api.removeMember("member-offline", "collection-offline")).rejects.toThrow("network down");

    deleteMock.mockResolvedValueOnce(response(204));
    await api.removeMember("member-offline", "collection-offline");

    expect(callKey(deleteMock, 1)).toBe(callKey(deleteMock, 0));
  });

  test.each([401, 403, 408, 425, 429, 500, 503])("keeps the key after an ambiguous status %i", async status => {
    const { api, deleteMock } = createApi();
    const tenant = `collection-status-${status}`;
    const member = `member-status-${status}`;

    deleteMock.mockResolvedValueOnce(response(status));
    await api.removeMember(member, tenant);

    deleteMock.mockResolvedValueOnce(response(204));
    await api.removeMember(member, tenant);

    expect(callKey(deleteMock, 1)).toBe(callKey(deleteMock, 0));
  });

  test.each([400, 404, 409])("uses a fresh key after a terminal status %i", async status => {
    const { api, deleteMock } = createApi();
    const tenant = `collection-terminal-${status}`;
    const member = `member-terminal-${status}`;

    deleteMock.mockResolvedValueOnce(response(status));
    await api.removeMember(member, tenant);

    deleteMock.mockResolvedValueOnce(response(204));
    await api.removeMember(member, tenant);

    expect(callKey(deleteMock, 1)).not.toBe(callKey(deleteMock, 0));
  });

  test("does not let a late response for an old key clear a newer pending key", async () => {
    const { api, deleteMock } = createApi();
    const resolvers: Array<(value: TResponse<void>) => void> = [];
    deleteMock.mockImplementation(() => new Promise(resolve => resolvers.push(resolve)));

    const first = api.removeMember("member-late", "collection-late");
    const retry = api.removeMember("member-late", "collection-late");

    expect(callKey(deleteMock, 1)).toBe(callKey(deleteMock, 0));

    resolvers[1]?.(response(204));
    await retry;

    const next = api.removeMember("member-late", "collection-late");
    expect(callKey(deleteMock, 2)).not.toBe(callKey(deleteMock, 0));

    resolvers[2]?.(response(503));
    await next;

    // The slow first attempt now answers successfully; it must not clear the
    // key that the newer attempt still needs.
    resolvers[0]?.(response(204));
    await first;

    const afterLate = api.removeMember("member-late", "collection-late");
    expect(callKey(deleteMock, 3)).toBe(callKey(deleteMock, 2));

    resolvers[3]?.(response(204));
    await afterLate;
  });

  test("does not reuse a key across collections or members", async () => {
    const { api, deleteMock } = createApi();

    await api.removeMember("member-scope", "collection-one");
    await api.removeMember("member-scope", "collection-two");
    await api.removeMember("other-member-scope", "collection-one");

    const first = callKey(deleteMock, 0);
    expect(callKey(deleteMock, 1)).not.toBe(first);
    expect(callKey(deleteMock, 2)).not.toBe(first);
  });
});
