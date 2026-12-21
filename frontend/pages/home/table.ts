import { useCollectionReader } from "~/composables/use-collection-reader";

export function itemsTable() {
  const reader = useCollectionReader();
  const collectionId = useViewPreferences().value.collectionId ?? "default";
  const { data: items, refresh } = useAsyncData(
    `items:${collectionId}`,
    async () => {
      const { data } = await reader.items.getAll({
        page: 1,
        pageSize: 5,
        orderBy: "createdAt",
        orderDirection: "desc",
      });
      return data?.items ?? [];
    },
    {
      deep: true,
    }
  );

  onServerEvent(ServerEvent.EntityMutation, () => {
    console.log("entity mutation");
    refresh();
  });

  return computed(() => {
    return {
      items: items.value || [],
    };
  });
}
