import { describe, expect, test } from "vitest";
import { fmtCurrency, fmtNumber, maybeUrl } from "./utils";

describe("fmtNumber follows the requested locale", () => {
  test("uses Russian decimal and grouping separators", () => {
    expect(fmtNumber(2, "ru", 1)).toBe("2,0");
    expect(fmtNumber(1000, "ru", 0).replace(/\s/g, " ")).toBe("1 000");
  });

  test("keeps English formatting", () => {
    expect(fmtNumber(2, "en-US", 1)).toBe("2.0");
    expect(fmtNumber(1000, "en-US", 0)).toBe("1,000");
  });
});

describe("fmtCurrency uses currency defaults when decimals are not cached", () => {
  test("keeps zero-decimal currencies without a network preload", () => {
    expect(fmtCurrency(1234.5, "JPY", "en-US")).toBe("¥1,235");
  });
});

describe("maybeURL works as expected", () => {
  test("basic valid URL case", () => {
    const result = maybeUrl("https://example.com");
    expect(result.isUrl).toBe(true);
    expect(result.url).toBe("https://example.com");
    expect(result.text).toBe("https://example.com");
  });

  test("special URL syntax", () => {
    const result = maybeUrl("[My Text](http://example.com)");
    expect(result.isUrl).toBe(true);
    expect(result.url).toBe("http://example.com");
    expect(result.text).toBe("My Text");
  });

  test("not a url", () => {
    const result = maybeUrl("not a url");
    expect(result.isUrl).toBe(false);
    expect(result.url).toBe("");
    expect(result.text).toBe("");
  });

  test("malformed special syntax", () => {
    const result = maybeUrl("[My Text(http://example.com)");
    expect(result.isUrl).toBe(false);
    expect(result.url).toBe("");
    expect(result.text).toBe("");
  });

  test("javascript scheme in special syntax is rejected", () => {
    const result = maybeUrl("[Click Me](javascript:alert(1))");
    expect(result.isUrl).toBe(false);
    expect(result.url).toBe("");
    expect(result.text).toBe("");
  });

  test("data scheme in special syntax is rejected", () => {
    const result = maybeUrl("[Click Me](data:text/html,<script>alert(1)</script>)");
    expect(result.isUrl).toBe(false);
    expect(result.url).toBe("");
    expect(result.text).toBe("");
  });
});
