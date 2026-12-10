import { computed } from "vue";
import { docsLinkContext, resolveDocsLink } from "~/lib/docs-links";
import { useAppStatus } from "~/composables/use-app-status";

/**
 * Resolves HomeBox help links against the help site configured by the
 * deployment. The public status carries the address only in hosted mode, so
 * self-hosted and unconfigured deployments keep the upstream links.
 */
export function useDocsLinks() {
  const { status } = useAppStatus();
  const context = computed(() => docsLinkContext(status.value));

  return {
    docsLink: (upstream: string) => resolveDocsLink(upstream, context.value),
  };
}
