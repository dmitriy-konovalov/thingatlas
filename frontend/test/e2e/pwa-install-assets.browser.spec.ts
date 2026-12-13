import { expect, test } from "@playwright/test";
import type { APIRequestContext, Page } from "@playwright/test";
import { iconPurposes, iconSizes, readPngHeader } from "../../scripts/pwa-assets.mjs";

interface ManifestIcon {
  src: string;
  sizes: string;
  type: string;
  purpose?: string;
}

interface WebAppManifest {
  start_url: string;
  scope: string;
  display: string;
  background_color: string;
  icons: ManifestIcon[];
}

async function fetchManifest(request: APIRequestContext) {
  const response = await request.get("/manifest.webmanifest");

  expect(response.status()).toBe(200);
  expect(response.headers()["content-type"]).toContain("application/manifest+json");

  return (await response.json()) as WebAppManifest;
}

function readPngSize(data: Buffer) {
  const header = readPngHeader(data);

  expect(header).not.toBeNull();

  return { width: header!.width, height: header!.height };
}

function hexToRgb(hex: string) {
  const value = hex.replace("#", "");

  return [
    Number.parseInt(value.slice(0, 2), 16),
    Number.parseInt(value.slice(2, 4), 16),
    Number.parseInt(value.slice(4, 6), 16),
  ] as [number, number, number];
}

async function analyzeIcon(page: Page, request: APIRequestContext, src: string, background: [number, number, number]) {
  const response = await request.get(`/${src}`);

  expect(response.status(), src).toBe(200);

  const dataUrl = `data:image/png;base64,${(await response.body()).toString("base64")}`;

  return page.evaluate(
    async ({ dataUrl, background }) => {
      const image = new Image();

      image.src = dataUrl;
      await image.decode();

      const size = image.naturalWidth;
      const canvas = document.createElement("canvas");

      canvas.width = size;
      canvas.height = size;

      const context = canvas.getContext("2d", { willReadFrequently: true });

      if (!context) {
        throw new Error("canvas 2D context is unavailable");
      }

      context.drawImage(image, 0, 0);
      const { data } = context.getImageData(0, 0, size, size);
      const [bgRed, bgGreen, bgBlue] = background;
      const center = size / 2;
      const safeRadius = size * 0.4;
      let safeZoneViolations = 0;
      let bluePixels = 0;
      let darkPixels = 0;
      let arrivalPixels = 0;

      for (let y = 0; y < size; y++) {
        for (let x = 0; x < size; x++) {
          const offset = (y * size + x) * 4;
          const red = data[offset]!;
          const green = data[offset + 1]!;
          const blue = data[offset + 2]!;
          const alpha = data[offset + 3]!;
          const distanceFromBackground = Math.max(
            Math.abs(red - bgRed),
            Math.abs(green - bgGreen),
            Math.abs(blue - bgBlue)
          );

          if (alpha === 255 && distanceFromBackground > 8) {
            const distanceFromCenter = Math.hypot(x + 0.5 - center, y + 0.5 - center);

            if (distanceFromCenter > safeRadius + 0.5) {
              safeZoneViolations++;
            }

            if (blue > red + 20 && blue > green + 20 && blue > 60) {
              bluePixels++;
            }

            // The route stroke is the darkest part of the sign.
            if (red + green + blue < 360) {
              darkPixels++;
            }

            // The arrival dot is the saturated middle blue, unlike the pale
            // house fill and the navy stroke.
            if (red < 80 && blue > red + 40 && blue > green + 20) {
              arrivalPixels++;
            }
          }
        }
      }

      const corners = [
        [0, 0],
        [size - 1, 0],
        [0, size - 1],
        [size - 1, size - 1],
      ].map(([x, y]) => {
        const offset = (y! * size + x!) * 4;

        return {
          alpha: data[offset + 3],
          red: data[offset],
          green: data[offset + 1],
          blue: data[offset + 2],
        };
      });

      return { size, corners, safeZoneViolations, bluePixels, darkPixels, arrivalPixels };
    },
    { dataUrl, background }
  );
}

test.describe("PWA install assets", () => {
  test("serves the manifest and every declared install image", async ({ request }) => {
    const manifest = await fetchManifest(request);
    const regular = manifest.icons.filter(icon => iconPurposes(icon).includes("any"));
    const maskable = manifest.icons.filter(icon => iconPurposes(icon).includes("maskable"));

    expect(manifest.start_url).toBe("/home");
    expect(manifest.scope).toBe("/");
    expect(manifest.display).toBe("standalone");

    expect(regular.map(icon => icon.sizes)).toEqual(expect.arrayContaining(["192x192", "512x512"]));
    expect(maskable).toHaveLength(1);

    for (const icon of maskable) {
      expect(regular.map(entry => entry.src)).not.toContain(icon.src);
    }

    for (const icon of manifest.icons) {
      const [width, height] = iconSizes(icon)[0]!.split("x").map(Number);
      const response = await request.get(`/${icon.src}`);

      expect(icon.type, icon.src).toBe("image/png");
      expect(response.status(), icon.src).toBe(200);
      expect(response.headers()["content-type"], icon.src).toContain("image/png");
      expect(readPngSize(await response.body()), icon.src).toEqual({
        width,
        height,
      });
    }

    for (const asset of ["/mask-icon-address.svg"]) {
      expect((await request.get(asset)).status(), asset).toBe(200);
    }

    const serviceWorker = await request.get("/sw.js");

    expect(serviceWorker.status()).toBe(200);
    expect(serviceWorker.headers()["content-type"]).toContain("javascript");
  });

  test("registers the service worker", async ({ page }) => {
    await page.goto("/");

    await expect
      .poll(
        async () => page.evaluate(async () => (await navigator.serviceWorker.getRegistration())?.active?.state ?? ""),
        { timeout: 15000 }
      )
      .toBe("activated");

    const scriptURL = await page.evaluate(async () => {
      const registration = await navigator.serviceWorker.getRegistration();

      return registration?.active?.scriptURL ?? "";
    });

    expect(scriptURL).toMatch(/\/sw\.js$/);
  });

  test("shows the Atlas mark on regular icons and keeps the maskable one opaque and safe", async ({
    page,
    request,
  }) => {
    const manifest = await fetchManifest(request);
    const regular = manifest.icons.filter(icon => iconPurposes(icon).includes("any"));
    const [maskable] = manifest.icons.filter(icon => iconPurposes(icon).includes("maskable"));
    const background = hexToRgb(manifest.background_color);

    expect(maskable).toBeDefined();

    for (const icon of regular) {
      const analysis = await analyzeIcon(page, request, icon.src, background);

      expect(analysis.size).toBe(Number(iconSizes(icon)[0]!.split("x")[0]));
      expect(analysis.bluePixels, `${icon.src} should contain the Atlas mark`).toBeGreaterThan(100);
      expect(analysis.darkPixels, `${icon.src} should keep the route stroke`).toBeGreaterThan(100);
      expect(analysis.arrivalPixels, `${icon.src} should keep the arrival dot`).toBeGreaterThan(20);
    }

    const analysis = await analyzeIcon(page, request, maskable!.src, background);

    expect(analysis.size).toBe(512);
    expect(analysis.bluePixels).toBeGreaterThan(100);
    expect(analysis.darkPixels).toBeGreaterThan(500);
    expect(analysis.arrivalPixels).toBeGreaterThan(100);
    expect(analysis.safeZoneViolations).toBe(0);

    for (const corner of analysis.corners) {
      expect(corner.alpha).toBe(255);
      expect([corner.red, corner.green, corner.blue]).toEqual(background);
    }
  });
});
