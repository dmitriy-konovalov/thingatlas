import { describe, expect, test } from "vitest";
import { productNameForLocale } from "./product-name";

describe("product name", () => {
  test.each([
    ["ru", "Атлас вещей"],
    ["ru-RU", "Атлас вещей"],
    ["ru_RU", "Атлас вещей"],
    ["en", "ThingAtlas"],
    ["en-US", "ThingAtlas"],
    ["de", "ThingAtlas"],
    ["", "ThingAtlas"],
    [null, "ThingAtlas"],
    [undefined, "ThingAtlas"],
  ])("renders %s as %s", (locale, expected) => {
    expect(productNameForLocale(locale)).toBe(expected);
  });
});
