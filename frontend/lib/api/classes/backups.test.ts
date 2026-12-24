import { afterEach, describe, expect, test, vi } from "vitest";
import { Requests } from "../../requests";
import { BackupsAPI } from "./backups";

class FakeXMLHttpRequest {
  static last: FakeXMLHttpRequest | null = null;

  method = "";
  url = "";
  headers: Record<string, string> = {};
  body: unknown = null;
  status = 0;
  statusText = "";
  responseText = "{}";
  timeout = 0;
  upload: { onprogress?: (event: ProgressEvent) => void; onload?: () => void } = {};
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;

  constructor() {
    FakeXMLHttpRequest.last = this;
  }

  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }

  setRequestHeader(key: string, value: string) {
    this.headers[key] = value;
  }

  getAllResponseHeaders() {
    return "content-type: application/json\r\n";
  }

  send(body: unknown) {
    this.body = body;
  }

  abort() {
    this.onabort?.();
  }

  emitProgress(loaded: number, total: number) {
    this.upload.onprogress?.({
      lengthComputable: true,
      loaded,
      total,
    } as ProgressEvent);
  }

  emitUploadComplete() {
    this.upload.onload?.();
  }

  respond(status: number) {
    this.status = status;
    this.statusText = status >= 400 ? "Error" : "OK";
    this.onload?.();
  }
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("BackupsAPI.importZip", () => {
  test("passes preserveIds in the query and reports upload progress", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXMLHttpRequest);
    const api = new BackupsAPI(new Requests("", "", { "X-Tenant": "collection-1" }));
    const progress = vi.fn();
    const completed = vi.fn();
    const file = new Blob(["zip-bytes"], { type: "application/zip" });

    const promise = api.importZip(file, {
      preserveIds: true,
      onUploadProgress: progress,
      onUploadComplete: completed,
    });
    const xhr = FakeXMLHttpRequest.last!;

    expect(xhr.method).toBe("POST");
    expect(xhr.url).toBe("/api/v1/group/import?preserveIds=true");
    expect(xhr.headers["X-Tenant"]).toBe("collection-1");
    expect(xhr.timeout).toBe(0);
    expect(xhr.body).toBeInstanceOf(FormData);
    expect((xhr.body as FormData).get("file")).toBeInstanceOf(Blob);

    xhr.emitProgress(512, 1024);
    xhr.emitUploadComplete();
    expect(progress).toHaveBeenCalledWith({
      loaded: 512,
      total: 1024,
      percent: 50,
    });
    expect(completed).toHaveBeenCalledOnce();

    xhr.respond(202);
    await expect(promise).resolves.toMatchObject({ status: 202, error: false });
  });

  test("sends preserveIds=false by default", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXMLHttpRequest);
    const api = new BackupsAPI(new Requests(""));

    const promise = api.importZip(new Blob(["zip"]));
    const xhr = FakeXMLHttpRequest.last!;

    expect(xhr.url).toBe("/api/v1/group/import?preserveIds=false");
    xhr.respond(409);
    await expect(promise).resolves.toMatchObject({ status: 409, error: true });
  });
});
