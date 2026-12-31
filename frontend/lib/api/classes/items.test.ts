import { describe, expect, test, vi } from "vitest";
import type { RequestArgs, Requests, TResponse } from "../../requests/requests";
import type { EntityHistoryPage } from "../types/data-contracts";
import { ItemsApi } from "./items";

function createApi() {
  const page: EntityHistoryPage = { items: [], nextCursor: "next-cursor" };
  const getMock = vi.fn<(args: RequestArgs<unknown>) => Promise<TResponse<EntityHistoryPage>>>();
  getMock.mockImplementation(async () => ({
    status: 200,
    error: false,
    data: page,
    response: new Response(JSON.stringify(page), { status: 200 }),
  }));
  const api = new ItemsApi({ get: getMock } as unknown as Requests, "");
  return { api, getMock, page };
}

describe("ItemsApi history", () => {
  test("requests the entity history endpoint with the selected filter and cursor", async () => {
    const { api, getMock, page } = createApi();

    const result = await api.history.get("entity-1", { kind: "movement", limit: 25, cursor: "cursor-1" });

    expect(getMock).toHaveBeenCalledOnce();
    expect(getMock.mock.calls[0]?.[0]?.url).toBe(
      "/api/v1/entities/entity-1/history?kind=movement&limit=25&cursor=cursor-1"
    );
    expect(result).toMatchObject({ status: 200, error: false, data: page });
  });

  test("omits empty query parameters and accepts no query", async () => {
    const { api, getMock } = createApi();

    await api.history.get("entity-2");
    await api.history.get("entity-3", { kind: "all", cursor: "" });

    expect(getMock.mock.calls[0]?.[0]?.url).toBe("/api/v1/entities/entity-2/history");
    expect(getMock.mock.calls[1]?.[0]?.url).toBe("/api/v1/entities/entity-3/history?kind=all");
  });
});
