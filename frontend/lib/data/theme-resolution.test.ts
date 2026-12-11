import { describe, expect, it } from "vitest";
import { hostedDefaultTheme, isDaisyTheme, resolveTheme, selfHostedDefaultTheme } from "./themes";

describe("deployment theme default", () => {
  it("starts a hosted deployment in Atlas when no theme is saved", () => {
    expect(hostedDefaultTheme).toBe("atlas");
    expect(resolveTheme(null, true)).toBe("atlas");
  });

  it("keeps HomeBox as the self-hosted first paint", () => {
    expect(selfHostedDefaultTheme).toBe("homebox");
    expect(resolveTheme(null, false)).toBe("homebox");
  });

  it("keeps an explicit saved theme in both deployment modes", () => {
    for (const cloud of [true, false]) {
      expect(resolveTheme("homebox", cloud)).toBe("homebox");
      expect(resolveTheme("atlas", cloud)).toBe("atlas");
      expect(resolveTheme("night", cloud)).toBe("night");
    }
  });

  it("ignores values that are not selectable themes", () => {
    expect(isDaisyTheme("dark")).toBe(false);
    expect(resolveTheme("dark", true)).toBe("atlas");
    expect(resolveTheme("not-a-theme", false)).toBe("homebox");
    expect(resolveTheme(42, false)).toBe("homebox");
  });
});
