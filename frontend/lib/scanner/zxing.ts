/**
 * Emscripten locator used by the bundled AR worker. The ZXing reader wasm is
 * emitted as a versioned local build asset and precached with the SPA shell,
 * so the first offline AR start never reaches the package's default CDN.
 */
export function zxingLocateFile(localWasmUrl: string): (path: string, prefix: string) => string {
  return (path, prefix) => (path.endsWith(".wasm") ? localWasmUrl : `${prefix}${path}`);
}
