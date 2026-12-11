import { describe, expect, it } from "vitest";
import { pwaManifest } from "./pwa-manifest";

describe("pwaManifest", () => {
  it("publishes the public Atlas name and palette", () => {
    expect(pwaManifest.name).toBe("Атлас вещей");
    expect(pwaManifest.short_name).toBe("Атлас вещей");
    expect(pwaManifest.description).toBe("Инвентарь коллекций: у каждой вещи есть адрес.");
    expect(pwaManifest.lang).toBe("ru");
    expect(pwaManifest.theme_color).toBe("#304F73");
    expect(pwaManifest.background_color).toBe("#DCE9F7");
    expect(pwaManifest.start_url).toBe("/home");
  });
});
