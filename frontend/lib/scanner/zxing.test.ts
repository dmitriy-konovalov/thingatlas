import { describe, expect, test } from "vitest";
import { zxingLocateFile } from "./zxing";

describe("bundled ZXing WebAssembly loader", () => {
  test("serves the reader wasm from the local build asset instead of the CDN", () => {
    const locateFile = zxingLocateFile("/_nuxt/zxing_reader-abc123.wasm");

    expect(locateFile("zxing_reader.wasm", "https://cdn.example/")).toBe("/_nuxt/zxing_reader-abc123.wasm");
    expect(locateFile("other.js", "/assets/")).toBe("/assets/other.js");
  });
});
