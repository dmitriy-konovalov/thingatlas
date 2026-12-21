import { describe, expect, test } from "vitest";
import { hasMaintenanceDate } from "./maintenance";

describe("hasMaintenanceDate", () => {
  test("requires a completed or scheduled date", () => {
    expect(hasMaintenanceDate({ completedDate: "", scheduledDate: "" })).toBe(false);
    expect(hasMaintenanceDate({ completedDate: "  ", scheduledDate: "" })).toBe(false);
  });

  test("accepts either date", () => {
    expect(hasMaintenanceDate({ completedDate: "2026-12-20", scheduledDate: "" })).toBe(true);
    expect(hasMaintenanceDate({ completedDate: "", scheduledDate: "2026-12-25" })).toBe(true);
  });
});
