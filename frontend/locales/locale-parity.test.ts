import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

const localesDir = fileURLToPath(new URL(".", import.meta.url));
const commercialKeys = [
  "itemLimitReached",
  "attachmentLimitReached",
  "collectionSlotLimitReached",
  "guestLimitReached",
  "collectionUnavailable",
] as const;

function shippedLocales(): string[] {
  return readdirSync(localesDir)
    .filter(name => name.endsWith(".json"))
    .sort();
}

describe("commercial error locale parity", () => {
  test("every shipped locale has a non-empty message for each commercial code", () => {
    const missing: string[] = [];

    for (const file of shippedLocales()) {
      const messages = JSON.parse(readFileSync(join(localesDir, file), "utf8")) as {
        api?: { errors?: { commercial?: Record<string, unknown> } };
      };
      const commercial = messages.api?.errors?.commercial;

      for (const key of commercialKeys) {
        const value = commercial?.[key];
        if (typeof value !== "string" || value.trim() === "") {
          missing.push(`${file}: api.errors.commercial.${key}`);
        }
      }
    }

    expect(missing).toEqual([]);
  });

  test("the parity check sees all shipped locale files", () => {
    expect(shippedLocales()).toContain("en.json");
    expect(shippedLocales()).toContain("ru.json");
    expect(shippedLocales().length).toBeGreaterThan(1);
  });
});
