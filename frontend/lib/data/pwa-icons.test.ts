import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { readPngHeader } from "../../scripts/pwa-assets.mjs";
import { pwaIcons } from "./pwa-manifest";

const publicDir = fileURLToPath(new URL("../../public/", import.meta.url));

function readIconHeader(src: string) {
  const header = readPngHeader(readFileSync(`${publicDir}${src}`));

  expect(header, src).not.toBeNull();

  return header!;
}

describe("PWA install icons", () => {
  it("declares regular and maskable icons without reusing the same file", () => {
    expect(pwaIcons).toEqual([
      {
        src: "pwa-192x192-address.png",
        sizes: "192x192",
        type: "image/png",
        purpose: "any",
      },
      {
        src: "pwa-512x512-address.png",
        sizes: "512x512",
        type: "image/png",
        purpose: "any",
      },
      {
        src: "pwa-maskable-512x512-address.png",
        sizes: "512x512",
        type: "image/png",
        purpose: "maskable",
      },
    ]);
  });

  it.each(pwaIcons)("$src is a $sizes PNG", icon => {
    const [width, height] = icon.sizes.split("x").map(Number);

    expect(readIconHeader(icon.src)).toMatchObject({ width, height });
  });

  it("uses an opaque image for the maskable icon", () => {
    const maskable = pwaIcons.find(icon => icon.purpose === "maskable");

    expect(maskable).toBeDefined();
    // PNG colour types 0 and 2 carry no alpha channel, so the whole icon is
    // opaque and Android never draws its own launcher background behind it.
    expect([0, 2]).toContain(readIconHeader(maskable!.src).colorType);
  });
});
