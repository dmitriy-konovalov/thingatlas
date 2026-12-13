import { expect, test } from "@playwright/test";
import type { APIRequestContext, Page } from "@playwright/test";
import { arrivalDot, housePath, oldGrid, oldRoute, wordmarkStart } from "../../scripts/brand-artwork.mjs";

// The approved home-address artwork: a continuous stroke traces the house and
// ends in the arrival dot. These strings make sure the served brand files carry
// the new sign instead of the previous grid mark.
const svgAssets = [
  "/favicon-address.svg",
  "/logo-full.svg",
  "/logo-full-inverse.svg",
  "/mark-color.svg",
  "/mark-inverse.svg",
  "/mask-icon-address.svg",
];

async function readAsset(request: APIRequestContext, path: string) {
  const response = await request.get(path);

  expect(response.status(), path).toBe(200);

  return response.text();
}

async function analyzeFavicon(page: Page, size: number) {
  const response = await page.request.get("/favicon-address.svg");

  expect(response.status(), "/favicon-address.svg").toBe(200);

  const dataUrl = `data:image/svg+xml;base64,${(await response.body()).toString("base64")}`;

  return page.evaluate(
    async ({ dataUrl, size }) => {
      const image = new Image();

      image.src = dataUrl;
      await image.decode();

      const canvas = document.createElement("canvas");

      canvas.width = size;
      canvas.height = size;

      const context = canvas.getContext("2d", { willReadFrequently: true });

      if (!context) {
        throw new Error("canvas 2D context is unavailable");
      }

      context.drawImage(image, 0, 0, size, size);
      const { data } = context.getImageData(0, 0, size, size);
      let inkPixels = 0;
      let darkPixels = 0;
      let arrivalPixels = 0;

      for (let offset = 0; offset < data.length; offset += 4) {
        const red = data[offset]!;
        const green = data[offset + 1]!;
        const blue = data[offset + 2]!;
        const alpha = data[offset + 3]!;

        // The plate is #DCE9F7; anything far from it is part of the sign.
        if (alpha > 0 && Math.max(Math.abs(red - 0xdc), Math.abs(green - 0xe9), Math.abs(blue - 0xf7)) > 8) {
          inkPixels++;

          if (red + green + blue < 360) {
            darkPixels++;
          }

          if (blue > red + 20 && blue > green + 20) {
            arrivalPixels++;
          }
        }
      }

      return { inkPixels, darkPixels, arrivalPixels };
    },
    { dataUrl, size }
  );
}

test.describe("Atlas brand assets", () => {
  test("serves the home-address sign in every brand SVG", async ({ request }) => {
    for (const asset of svgAssets) {
      const svg = await readAsset(request, asset);

      expect(svg, asset).toContain(housePath);
      expect(svg, asset).toContain(arrivalDot);
      expect(svg, asset).not.toContain(oldGrid);
      expect(svg, asset).not.toContain(oldRoute);
    }
  });

  test("keeps the full lockup wide enough for the traced wordmark", async ({ request }) => {
    for (const asset of ["/logo-full.svg", "/logo-full-inverse.svg"]) {
      const svg = await readAsset(request, asset);

      expect(svg, asset).toContain('viewBox="0 0 180 32"');
      expect(svg, asset).toContain(wordmarkStart);
    }
  });

  for (const size of [16, 32]) {
    test(`keeps the favicon legible at ${size}px`, async ({ page }) => {
      const analysis = await analyzeFavicon(page, size);

      // The house silhouette covers a good share of the plate, the route keeps
      // a dark stroke, and the arrival dot stays visible at both icon sizes.
      expect(analysis.inkPixels, `ink pixels at ${size}px`).toBeGreaterThan(size === 16 ? 24 : 90);
      expect(analysis.darkPixels, `dark stroke pixels at ${size}px`).toBeGreaterThan(size === 16 ? 6 : 30);
      expect(analysis.arrivalPixels, `arrival dot at ${size}px`).toBeGreaterThan(0);
    });
  }
});
