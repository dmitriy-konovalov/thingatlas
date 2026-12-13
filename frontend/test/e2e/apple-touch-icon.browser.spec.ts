import { expect, test } from "@playwright/test";

// Regression for #106: iOS reads the icon from the delivered document, before
// Vue runs, so the link lives in the built HTML (see nuxt.config.ts).
const iconPath = "/apple-touch-icon.png";

const readPngHeader = (body: Buffer) => {
  expect(body.subarray(1, 4).toString("ascii"), "PNG signature").toBe("PNG");

  const chunks: string[] = [];
  for (let offset = 8; offset + 12 <= body.length;) {
    const length = body.readUInt32BE(offset);
    chunks.push(body.subarray(offset + 4, offset + 8).toString("ascii"));
    offset += 12 + length;
  }

  // The IHDR chunk follows the signature: width (4 bytes), height (4),
  // bit depth (1), colour type (1).
  return {
    width: body.readUInt32BE(16),
    height: body.readUInt32BE(20),
    colorType: body[25],
    chunks,
  };
};

test.describe("Apple touch icon", () => {
  for (const route of ["/", "/home", "/200.html"]) {
    test(`declares the icon in the server HTML of ${route}`, async ({ request }) => {
      const response = await request.get(route);
      expect(response.status(), route).toBe(200);

      const html = await response.text();
      const tags = html.match(/<link\b[^>]*rel="apple-touch-icon"[^>]*>/gi) ?? [];
      expect(tags, `apple-touch-icon links in ${route}`).toHaveLength(1);
      expect(tags[0]).toContain('href="/apple-touch-icon.png"');
      expect(tags[0]).toContain('sizes="180x180"');

      // The shell must carry the icon itself: a client-rendered link is too
      // late to replace a tab icon the browser cached for the same URL.
      const favicons = html.match(/<link\b[^>]*rel="icon"[^>]*>/gi) ?? [];
      expect(favicons, `favicon links in ${route}`).toHaveLength(1);
      expect(favicons[0]).toContain('href="/favicon-address.svg"');
      expect(favicons[0]).toContain('type="image/svg+xml"');

      const maskIcons = html.match(/<link\b[^>]*rel="mask-icon"[^>]*>/gi) ?? [];
      expect(maskIcons, `mask-icon links in ${route}`).toHaveLength(1);
      expect(maskIcons[0]).toContain('href="/mask-icon-address.svg"');
    });
  }

  test("serves an opaque 180x180 PNG", async ({ request }) => {
    const response = await request.get(iconPath);
    expect(response.status(), iconPath).toBe(200);
    expect(response.headers()["content-type"], iconPath).toContain("image/png");

    const body = await response.body();
    const { width, height, colorType, chunks } = readPngHeader(body);
    expect({ width, height }, iconPath).toEqual({ width: 180, height: 180 });
    // Colour types 4 and 6 carry an alpha channel, and the optional tRNS
    // chunk makes the other types partly transparent. iOS renders transparent
    // pixels black, so the icon must be fully opaque.
    expect([0, 2], "PNG colour type").toContain(colorType);
    expect(chunks, "PNG chunks").not.toContain("tRNS");
  });

  test("keeps the favicon available", async ({ request }) => {
    const response = await request.get("/favicon-address.svg");
    expect(response.status(), "/favicon-address.svg").toBe(200);
    expect(response.headers()["content-type"], "/favicon-address.svg").toContain("image/svg+xml");
  });

  test("paints the home-address sign on the install background", async ({ page }) => {
    const response = await page.request.get(iconPath);
    expect(response.status(), iconPath).toBe(200);

    const dataUrl = `data:image/png;base64,${(await response.body()).toString("base64")}`;
    const analysis = await page.evaluate(async dataUrl => {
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
      let inkPixels = 0;
      let darkPixels = 0;
      let arrivalPixels = 0;

      for (let offset = 0; offset < data.length; offset += 4) {
        const red = data[offset]!;
        const green = data[offset + 1]!;
        const blue = data[offset + 2]!;

        // The plate is the manifest background colour #DCE9F7.
        if (Math.max(Math.abs(red - 0xdc), Math.abs(green - 0xe9), Math.abs(blue - 0xf7)) > 8) {
          inkPixels++;

          if (red + green + blue < 360) {
            darkPixels++;
          }

          if (red < 80 && blue > red + 40 && blue > green + 20) {
            arrivalPixels++;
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

        return [data[offset], data[offset + 1], data[offset + 2]];
      });

      return { inkPixels, darkPixels, arrivalPixels, corners };
    }, dataUrl);

    expect(analysis.inkPixels, "home-address sign").toBeGreaterThan(1000);
    expect(analysis.darkPixels, "route stroke").toBeGreaterThan(200);
    expect(analysis.arrivalPixels, "arrival dot").toBeGreaterThan(50);
    for (const corner of analysis.corners) {
      expect(corner).toEqual([0xdc, 0xe9, 0xf7]);
    }
  });
});
