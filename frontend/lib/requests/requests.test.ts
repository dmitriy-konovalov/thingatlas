import { afterEach, describe, expect, test, vi } from "vitest";
import { Requests } from "./requests";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Requests write guard", () => {
  test("returns a typed error without calling fetch when the guard refuses the request", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const requests = new Requests("", "", { "X-Tenant": "c1" });
    const seen: Array<{ method: string; url: string; headers: Record<string, string> }> = [];
    requests.setRequestGuard(request => {
      seen.push({ method: request.method, url: request.url, headers: { ...request.headers } });
      return new Response(JSON.stringify({ error: "Read-only mode", code: "offline_read_only" }), {
        status: 423,
        headers: { "Content-Type": "application/json" },
      });
    });

    const result = await requests.post({ url: "/api/v1/entities", body: { name: "Drill" } });

    expect(fetchMock).not.toHaveBeenCalled();
    expect(seen).toEqual([
      { method: "POST", url: "/api/v1/entities", headers: { "X-Tenant": "c1", "Content-Type": "application/json" } },
    ]);
    expect(result).toMatchObject({
      status: 423,
      error: true,
      data: { error: "Read-only mode", code: "offline_read_only" },
    });
  });

  test("still performs the request when the guard allows it", async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } })
    );
    vi.stubGlobal("fetch", fetchMock);
    const requests = new Requests("");
    requests.setRequestGuard(() => null);

    const result = await requests.get({ url: "/api/v1/entities" });

    expect(fetchMock).toHaveBeenCalledOnce();
    expect(result).toMatchObject({ status: 200, error: false, data: { ok: true } });
  });
});
