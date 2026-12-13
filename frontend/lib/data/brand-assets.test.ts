import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import {
  arrivalDot,
  faviconPlate,
  housePath,
  installPlate,
  oldGrid,
  oldRoute,
  routePath,
  wordmarkStart,
} from "../../scripts/brand-artwork.mjs";

const publicDir = fileURLToPath(new URL("../../public/", import.meta.url));
const pwaDir = fileURLToPath(new URL("../../assets/pwa/", import.meta.url));
const docsPublicDir = fileURLToPath(new URL("../../../docs/public/", import.meta.url));
const docsAssetsDir = fileURLToPath(new URL("../../../docs/src/assets/", import.meta.url));

function readAsset(directory: string, name: string) {
  return readFileSync(`${directory}${name}`, "utf8");
}

describe("Atlas brand artwork", () => {
  it.each(["mark-color.svg", "mark-inverse.svg", "favicon-address.svg", "mask-icon-address.svg"])(
    "%s carries the home-address sign",
    name => {
      const svg = readAsset(publicDir, name);

      expect(svg).toContain(housePath);
      expect(svg).toContain(routePath);
      expect(svg).toContain(arrivalDot);
      expect(svg).not.toContain(oldGrid);
      expect(svg).not.toContain(oldRoute);
    }
  );

  it("keeps the compact mark on the colour theme", () => {
    const svg = readAsset(publicDir, "mark-color.svg");

    expect(svg).toContain('fill="#c2dcf7"');
    expect(svg).toContain('stroke="#203752"');
    expect(svg).toContain('fill="#285b95"');
    expect(svg).not.toContain("#304f73");
  });

  it("keeps the blue house fill on the dark theme", () => {
    const svg = readAsset(publicDir, "mark-inverse.svg");

    // The Atlas header surface is #304F73, so the dark fill from the approved
    // source would disappear into it. The full-colour sign keeps the house
    // readable there; only the wordmark flips to the inverse colour.
    expect(svg).toContain('fill="#c2dcf7"');
    expect(svg).toContain('stroke="#203752"');
    expect(svg).toContain('fill="#285b95"');
    expect(svg).not.toContain("#304f73");
  });

  it.each([
    ["logo-full.svg", "#203752"],
    ["logo-full-inverse.svg", "#f4f8fd"],
  ])("%s pairs the sign with the stroke wordmark on its surface", (name, wordmark) => {
    const svg = readAsset(publicDir, name);

    expect(svg).toContain('viewBox="0 0 180 32"');
    expect(svg).toContain(housePath);
    expect(svg).toContain(arrivalDot);
    expect(svg).toContain(wordmarkStart);
    expect(svg).toContain(`stroke="${wordmark}" stroke-width="2"`);
  });

  it("keeps the full-colour sign in the inverse lockup", () => {
    const svg = readAsset(publicDir, "logo-full-inverse.svg");

    expect(svg).toContain('fill="#c2dcf7"');
    expect(svg).toContain('stroke="#203752" stroke-width="2.65"');
    expect(svg).toContain('stroke="#f4f8fd"');
  });

  it("gives the favicon an opaque plate so the sign reads on any tab bar", () => {
    expect(readAsset(publicDir, "favicon-address.svg")).toContain(faviconPlate);
  });

  it("keeps the public documentation favicons in sync with the core", () => {
    const favicon = readAsset(publicDir, "favicon-address.svg");

    expect(readAsset(docsPublicDir, "favicon.svg")).toBe(favicon);
    expect(readAsset(docsAssetsDir, "favicon.svg")).toBe(favicon);
  });

  it("renders the install images from the home-address sign", () => {
    for (const name of ["atlas-pwa-icon.svg", "atlas-pwa-maskable.svg"]) {
      const svg = readAsset(pwaDir, name);

      expect(svg, name).toContain(installPlate);
      expect(svg, name).toContain(housePath);
      expect(svg, name).toContain(arrivalDot);
      expect(svg, name).not.toContain(oldGrid);
    }
  });
});
