/**
 * Help links for the interface. Self-hosted installations keep the upstream
 * HomeBox documentation. A hosted deployment can name its own help site, and
 * only the pages that site covers are rewritten.
 */
import type { APISummary } from "~/lib/api/types/data-contracts";

export const HOMEBOX_DOCS_HOME = "https://homebox.software/en/";
export const HOMEBOX_TIPS_MULTI_TAB =
  "https://homebox.software/en/user-guide/tips-tricks#open-multiple-items-in-new-tabs";
export const HOMEBOX_TIPS_COPY = "https://homebox.software/en/user-guide/tips-tricks.html#copy-to-clipboard";

export interface DocsLinkContext {
  /** The hosted cloud mode is active. */
  cloud: boolean;
  /** Help site address configured by the deployment; empty when unset. */
  docsUrl?: string | null;
}

/**
 * Help-link context from the public status response. Hosted deployments
 * publish the configured address as `docs.url`; self-hosted responses and
 * deployments without an address leave it absent.
 */
export function docsLinkContext(status: Pick<APISummary, "cloud" | "docs"> | null | undefined): DocsLinkContext {
  return { cloud: status?.cloud === true, docsUrl: status?.docs?.url };
}

/**
 * Path of the help site that replaces each upstream page. The first help
 * release has no tips pages, so those links keep their upstream addresses.
 */
const HOSTED_PATHS: Readonly<Record<string, string>> = {
  [HOMEBOX_DOCS_HOME]: "",
};

/**
 * Help site base with a single trailing slash, or null when links must keep
 * their upstream addresses: self-hosted mode, or no configured address.
 */
function docsBaseURL(context: DocsLinkContext): string | null {
  if (!context.cloud) {
    return null;
  }
  const base = (context.docsUrl ?? "").trim().replace(/\/+$/, "");
  return base === "" ? null : `${base}/`;
}

/** Resolve one upstream HomeBox help link for the current deployment. */
export function resolveDocsLink(upstream: string, context: DocsLinkContext): string {
  const base = docsBaseURL(context);
  const path = HOSTED_PATHS[upstream];
  if (base === null || path === undefined) {
    return upstream;
  }
  return `${base}${path}`;
}
