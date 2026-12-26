import { describe, expect, test } from "vitest";
import { apiFailureMessage } from "./failure-message";

const t = (key: string) => (key === "errors.api_failure" ? "Ошибка запроса к серверу: " : key);

describe("apiFailureMessage", () => {
  test("appends the server error message instead of the boolean response flag", () => {
    expect(
      apiFailureMessage(t, {
        error: true,
        data: { error: "collection access is temporarily suspended", code: "collection_suspended" },
      })
    ).toBe("Ошибка запроса к серверу: collection access is temporarily suspended");
  });

  test("omits the trailing colon when the response has no string error detail", () => {
    expect(apiFailureMessage(t, { error: true, data: {} })).toBe("Ошибка запроса к серверу");
    expect(apiFailureMessage(t, { error: true, data: { error: true } })).toBe("Ошибка запроса к серверу");
  });

  test("does not render boolean or empty error values", () => {
    for (const data of [null, "failed", { error: "" }, { error: "   " }]) {
      expect(apiFailureMessage(t, { error: true, data })).toBe("Ошибка запроса к серверу");
    }
  });
});
