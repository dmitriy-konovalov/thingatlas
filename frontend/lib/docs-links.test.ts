import { describe, expect, test } from "vitest";
import {
  docsLinkContext,
  HOMEBOX_DOCS_HOME,
  HOMEBOX_TIPS_COPY,
  HOMEBOX_TIPS_MULTI_TAB,
  resolveDocsLink,
  type DocsLinkContext,
} from "./docs-links";

const hosted: DocsLinkContext = { cloud: true, docsUrl: "https://help.example.test/docs" };

describe("help links", () => {
  test("hosted mode sends the documentation home to the configured help site", () => {
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, hosted)).toBe("https://help.example.test/docs/");
  });

  test("a configured address with a trailing slash does not double it", () => {
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, { cloud: true, docsUrl: "https://help.example.test/docs/" })).toBe(
      "https://help.example.test/docs/"
    );
  });

  test("unset address keeps the upstream documentation home", () => {
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, { cloud: true })).toBe(HOMEBOX_DOCS_HOME);
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, { cloud: true, docsUrl: "" })).toBe(HOMEBOX_DOCS_HOME);
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, { cloud: true, docsUrl: null })).toBe(HOMEBOX_DOCS_HOME);
  });

  test("self-hosted mode ignores a configured help site", () => {
    expect(resolveDocsLink(HOMEBOX_DOCS_HOME, { ...hosted, cloud: false })).toBe(HOMEBOX_DOCS_HOME);
  });

  test("pages missing from the help site keep their upstream addresses", () => {
    for (const context of [hosted, { cloud: true }, { cloud: false }]) {
      expect(resolveDocsLink(HOMEBOX_TIPS_MULTI_TAB, context)).toBe(HOMEBOX_TIPS_MULTI_TAB);
      expect(resolveDocsLink(HOMEBOX_TIPS_COPY, context)).toBe(HOMEBOX_TIPS_COPY);
    }
  });
});

describe("help-link context", () => {
  const status = (cloud: boolean, docsURL?: string) => ({
    cloud,
    ...(docsURL === undefined ? {} : { docs: { url: docsURL } }),
  });

  test("hosted status carries the configured help address", () => {
    expect(docsLinkContext(status(true, "https://help.example.test/docs"))).toEqual({
      cloud: true,
      docsUrl: "https://help.example.test/docs",
    });
  });

  test("hosted status without a configured address has no help address", () => {
    expect(docsLinkContext(status(true))).toEqual({ cloud: true, docsUrl: undefined });
  });

  test("self-hosted and missing status keep the help site inactive", () => {
    expect(docsLinkContext(status(false, "https://help.example.test/docs"))).toEqual({
      cloud: false,
      docsUrl: "https://help.example.test/docs",
    });
    expect(docsLinkContext(null)).toEqual({ cloud: false, docsUrl: undefined });
    expect(docsLinkContext(undefined)).toEqual({ cloud: false, docsUrl: undefined });
  });
});
