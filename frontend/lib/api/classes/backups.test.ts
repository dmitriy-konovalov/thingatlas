import { afterEach, describe, expect, test, vi } from "vitest";
import { FakeXMLHttpRequest } from "../../../test/support/fake-xmlhttprequest";
import { Requests } from "../../requests";
import { BackupsAPI } from "./backups";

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
    expect(progress).toHaveBeenCalledWith({ loaded: 512, total: 1024 });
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
