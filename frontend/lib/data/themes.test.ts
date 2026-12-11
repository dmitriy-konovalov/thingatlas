import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { darkThemes, themes } from "./themes";

describe("theme registry", () => {
  it("offers Atlas in the standard theme picker", () => {
    const atlasOptions = themes.filter(theme => theme.value === "atlas");

    expect(atlasOptions).toEqual([{ label: "Atlas", value: "atlas" }]);
  });

  it("keeps Atlas out of the dark-theme list", () => {
    expect(darkThemes).not.toContain("atlas");
  });
});

describe("Atlas theme styles", () => {
  const css = readFileSync(new URL("../../assets/css/main.css", import.meta.url), "utf8");
  const atlasBlock = css.match(/\.theme-atlas\s*\{([^}]*)\}/)?.[1] ?? "";

  it("defines the palette roles from the issue", () => {
    for (const token of [
      "--atlas-canvas",
      "--atlas-surface",
      "--atlas-text",
      "--atlas-header",
      "--atlas-action",
      "--atlas-selection",
      "--atlas-action-hover",
      "--atlas-action-active",
      "--atlas-field-border",
      "--atlas-disabled-bg",
      "--atlas-disabled-text",
      "--atlas-success-text",
      "--atlas-warning-text",
      "--atlas-error-text",
      "--atlas-info-text",
    ]) {
      expect(atlasBlock, token).toContain(`${token}:`);
    }
  });

  it("maps the core tokens to the Atlas roles", () => {
    expect(atlasBlock).toContain("--background: var(--atlas-surface)");
    expect(atlasBlock).toContain("--background-accent: var(--atlas-canvas)");
    expect(atlasBlock).toContain("--foreground: var(--atlas-text)");
    expect(atlasBlock).toContain("--primary: var(--atlas-action)");
    expect(atlasBlock).toContain("--secondary: var(--atlas-header)");
    expect(atlasBlock).toContain("--accent: var(--atlas-selection)");
    expect(atlasBlock).toContain("--input: var(--atlas-field-border)");
    expect(atlasBlock).toContain("--ring: var(--atlas-action)");
  });
});
