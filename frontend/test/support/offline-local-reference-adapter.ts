import { createLocalReferenceAdapter, type TemplateLocalReferenceAdapter } from "../../lib/offline/local-references";

/** Test adapter that can stage local tags/types before #248 commands land. */
export function createLocalReferenceTestAdapter(seed: {
  localTags?: Record<string, string>;
  localEntityTypes?: Record<string, string>;
}): TemplateLocalReferenceAdapter {
  const base = createLocalReferenceAdapter();
  return {
    resolve(context, request) {
      if (request.kind === "tag" && seed.localTags && Object.hasOwn(seed.localTags, request.id)) {
        return {
          exists: true,
          dependencyCommandId: seed.localTags[request.id] ?? null,
          versionBind: null,
        };
      }
      if (request.kind === "entityType" && seed.localEntityTypes && Object.hasOwn(seed.localEntityTypes, request.id)) {
        return {
          exists: true,
          dependencyCommandId: seed.localEntityTypes[request.id] ?? null,
          versionBind: null,
        };
      }
      return base.resolve(context, request);
    },
  };
}
