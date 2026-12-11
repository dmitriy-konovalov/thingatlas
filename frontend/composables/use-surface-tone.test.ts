import { describe, expect, it } from "vitest";
import { lightnessFromHsl } from "./use-surface-tone";

describe("surface tone", () => {
  it("reads the lightness of a Tailwind HSL token", () => {
    expect(lightnessFromHsl("212.239 41.104% 31.961%")).toBeCloseTo(31.961);
    expect(lightnessFromHsl("hsl(0 0% 92%)")).toBe(92);
  });

  it("leaves unresolved or missing values alone", () => {
    expect(lightnessFromHsl("var(--atlas-header)")).toBeNull();
    expect(lightnessFromHsl("")).toBeNull();
    expect(lightnessFromHsl(null)).toBeNull();
  });
});
