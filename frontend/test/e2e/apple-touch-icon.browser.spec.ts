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
    const response = await request.get("/favicon.svg");
    expect(response.status(), "/favicon.svg").toBe(200);
    expect(response.headers()["content-type"], "/favicon.svg").toContain("image/svg+xml");
  });
});
