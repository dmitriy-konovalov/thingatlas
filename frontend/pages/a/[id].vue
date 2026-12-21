<script setup lang="ts">
  import { linkedCollectionId } from "~/lib/collection-link";
  import { buildAssetListPath } from "~/lib/offline/labels";

  definePageMeta({
    middleware: ["auth"],
  });

  const route = useRoute();
  const resolver = useLabelResolver();
  const assetId = computed<string>(() => route.params.id as string);
  const explicitCollectionId = computed<string | null>(() => linkedCollectionId(route.query));

  await useAsyncData(
    () => `a/${assetId.value}?collection=${explicitCollectionId.value ?? ""}`,
    async () => {
      const resolution = await resolver.resolveAsset(assetId.value, explicitCollectionId.value);
      if (resolution.type === "entity" || resolution.type === "assets") {
        await navigateTo(resolution.path, { replace: true, redirectCode: 302 });
        return true;
      }
      await navigateTo(buildAssetListPath(assetId.value, explicitCollectionId.value), {
        replace: true,
        redirectCode: 302,
      });
      return true;
    },
    {
      watch: [assetId, explicitCollectionId],
    }
  );
</script>

<template>
  <div></div>
</template>
