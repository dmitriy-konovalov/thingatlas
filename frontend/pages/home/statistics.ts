import { useI18n } from "vue-i18n";
import { useCollectionReader } from "~/composables/use-collection-reader";

type StatCard = {
  label: string;
  value: number;
  type: "currency" | "number";
};

export function statCardData() {
  const { t } = useI18n();
  const reader = useCollectionReader();
  const collectionId = useViewPreferences().value.collectionId ?? "default";

  const { data: statistics } = useAsyncData(
    `statistics:${collectionId}`,
    async () => {
      const { data } = await reader.stats.group();
      return data;
    },
    {
      deep: true,
    }
  );

  return computed(() => {
    return [
      {
        label: t("home.total_value"),
        value: statistics.value?.totalItemPrice || 0,
        type: "currency",
      },
      {
        label: t("home.total_items"),
        value: statistics.value?.totalItems || 0,
        type: "number",
      },
      {
        label: t("home.total_locations"),
        value: statistics.value?.totalLocations || 0,
        type: "number",
      },
      {
        label: t("home.total_tags"),
        value: statistics.value?.totalTags || 0,
        type: "number",
      },
    ] as StatCard[];
  });
}
