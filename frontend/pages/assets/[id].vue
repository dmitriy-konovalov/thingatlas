<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import ItemCard from "~/components/Item/Card.vue";
  import OfflineNotice from "~/components/App/OfflineNotice.vue";
  import { linkedCollectionId } from "~/lib/collection-link";
  import type { ResolvedLabelAssets } from "~/composables/use-label-resolver";

  const { t } = useI18n();

  definePageMeta({
    middleware: ["auth"],
  });

  const route = useRoute();
  const resolver = useLabelResolver();

  const assetId = computed<string>(() => route.params.id as string);
  const explicitCollectionId = computed<string | null>(() => linkedCollectionId(route.query));

  type AssetViewState =
    { kind: "list"; data: ResolvedLabelAssets } | { kind: "not_found_in_copy" } | { kind: "unavailable" };

  const state = ref<AssetViewState | null>(null);

  await useAsyncData(
    () => `asset/${assetId.value}?collection=${explicitCollectionId.value ?? ""}`,
    async () => {
      state.value = null;
      const resolution = await resolver.resolveAsset(assetId.value, explicitCollectionId.value);
      if (resolution.type === "entity") {
        await navigateTo(resolution.path, { replace: true, redirectCode: 302 });
        return;
      }
      if (resolution.type === "assets") {
        state.value = { kind: "list", data: resolution };
        return;
      }
      if (resolution.type === "not_found") {
        if (resolution.source === "online") {
          toast.error(t("items.toast.asset_not_found"));
          await navigateTo("/home");
          return;
        }
        state.value = { kind: "not_found_in_copy" };
        return;
      }
      state.value = { kind: "unavailable" };
    },
    {
      watch: [assetId, explicitCollectionId],
    }
  );
</script>

<template>
  <BaseContainer>
    <section v-if="state?.kind === 'list'">
      <BaseSectionHeader class="mb-5"> {{ $t("items.associated_with_multiple") }} </BaseSectionHeader>
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <ItemCard v-for="item in state.data.matches" :key="item.id" :item="item" />
      </div>
    </section>
    <OfflineNotice v-else-if="state?.kind === 'not_found_in_copy'" message-key="offline.label_not_found_in_copy" />
    <OfflineNotice
      v-else-if="state?.kind === 'unavailable'"
      message-key="offline.collection_unavailable"
      test-id="offline-collection-unavailable"
    />
  </BaseContainer>
</template>
