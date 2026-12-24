import { afterEach, describe, expect, test, vi } from "vitest";
import { Requests, UploadAbortError, UploadNetworkError } from "./requests";

afterEach(() => {
  vi.unstubAllGlobals();
});

class FakeXMLHttpRequest {
  static last: FakeXMLHttpRequest | null = null;

  method = "";
  url = "";
  async = false;
  headers: Record<string, string> = {};
  body: unknown = null;
  status = 0;
  statusText = "";
  responseText = "";
  responseHeaders = "content-type: application/json\r\n";
  timeout = 0;
  aborted = false;
  upload: {
    onprogress?: (event: ProgressEvent) => void;
    onload?: () => void;
  } = {};
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;

  constructor() {
    FakeXMLHttpRequest.last = this;
  }

  open(method: string, url: string, async: boolean) {
    this.method = method;
    this.url = url;
    this.async = async;
  }

  setRequestHeader(key: string, value: string) {
    this.headers[key] = value;
  }

  getAllResponseHeaders() {
    return this.responseHeaders;
  }

  send(body: unknown) {
    this.body = body;
  }

  abort() {
    this.aborted = true;
    this.onabort?.();
  }

  emitProgress(loaded: number, total: number) {
    this.upload.onprogress?.({ lengthComputable: true, loaded, total } as ProgressEvent);
  }

  emitUploadComplete() {
    this.upload.onload?.();
  }

  respond(status: number, body: string) {
    this.status = status;
    this.statusText = status >= 400 ? "Error" : "OK";
    this.responseText = body;
    this.onload?.();
  }
}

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

describe("Requests multipart upload", () => {
  test("streams form data with headers, progress and parsed response without a timeout", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXMLHttpRequest);
    const requests = new Requests("", "token-1", { "X-Tenant": "c1" });
    const progress = vi.fn();
    const completed = vi.fn();
    const guardHeaders: Array<Record<string, string>> = [];
    requests.setRequestGuard(request => {
      guardHeaders.push(request.headers);
      return null;
    });
    const form = new FormData();
    form.append("file", new Blob(["zip"]), "backup.zip");

    const promise = requests.postUpload<{ item: { id: string } }>({
      url: "/api/v1/group/import?preserveIds=true",
      data: form,
      onUploadProgress: progress,
      onUploadComplete: completed,
    });
    const xhr = FakeXMLHttpRequest.last!;

    expect(xhr.method).toBe("POST");
    expect(xhr.url).toBe("/api/v1/group/import?preserveIds=true");
    expect(xhr.timeout).toBe(0);
    expect(xhr.headers).toEqual({ "X-Tenant": "c1", Authorization: "token-1" });
    expect(xhr.headers["Content-Type"]).toBeUndefined();
    expect(xhr.body).toBe(form);
    expect(guardHeaders).toEqual([{ "X-Tenant": "c1", Authorization: "token-1" }]);

    xhr.emitProgress(25, 100);
    xhr.emitProgress(100, 100);
    xhr.emitUploadComplete();
    expect(progress.mock.calls).toEqual([[{ loaded: 25, total: 100 }], [{ loaded: 100, total: 100 }]]);
    expect(completed).toHaveBeenCalledOnce();

    xhr.respond(202, JSON.stringify({ item: { id: "import-1" } }));
    await expect(promise).resolves.toMatchObject({
      status: 202,
      error: false,
      data: { item: { id: "import-1" } },
    });
  });

  test("returns HTTP failures as typed errors", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXMLHttpRequest);
    const requests = new Requests("");
    const promise = requests.postUpload<void>({ url: "/api/v1/group/import", data: new FormData() });
    FakeXMLHttpRequest.last!.respond(413, JSON.stringify({ error: "too large" }));
    await expect(promise).resolves.toMatchObject({ status: 413, error: true });
  });

  test("reports network failures and aborts separately", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXMLHttpRequest);
    const requests = new Requests("");

    const network = requests.postUpload<void>({ url: "/api/v1/group/import", data: new FormData() });
    FakeXMLHttpRequest.last!.onerror?.();
    await expect(network).rejects.toBeInstanceOf(UploadNetworkError);

    const controller = new AbortController();
    const aborted = requests.postUpload<void>({
      url: "/api/v1/group/import",
      data: new FormData(),
      signal: controller.signal,
    });
    controller.abort();
    expect(FakeXMLHttpRequest.last!.aborted).toBe(true);
    await expect(aborted).rejects.toBeInstanceOf(UploadAbortError);
  });

  test("runs the request guard before opening XMLHttpRequest", async () => {
    const constructed = vi.fn();
    vi.stubGlobal(
      "XMLHttpRequest",
      class extends FakeXMLHttpRequest {
        constructor() {
          super();
          constructed();
        }
      }
    );
    const requests = new Requests("");
    requests.setRequestGuard(
      () =>
        new Response(JSON.stringify({ error: "Read-only mode" }), {
          status: 423,
          headers: { "Content-Type": "application/json" },
        })
    );

    const result = await requests.postUpload<void>({ url: "/api/v1/group/import", data: new FormData() });

    expect(constructed).not.toHaveBeenCalled();
    expect(result).toMatchObject({ status: 423, error: true, data: { error: "Read-only mode" } });
  });
});
