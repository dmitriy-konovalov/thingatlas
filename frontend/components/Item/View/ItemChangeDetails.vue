<script setup lang="ts">
  import { Dialog, DialogContent, DialogFooter, DialogTitle, DialogHeader } from "@/components/ui/dialog";
  import { Button } from "@/components/ui/button";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import type { EntityPatch, EntitySummary, TagOut } from "~/lib/api/types/data-contracts";
  import LocationSelector from "~/components/Location/Selector.vue";
  import MdiLoading from "~icons/mdi/loading";
  import { toast } from "~/components/ui/sonner";
  import { useI18n } from "vue-i18n";
  import TagSelector from "~/components/Tag/Selector.vue";
  import { useEntityActions } from "~/composables/use-entity-actions";

  const { closeDialog, registerOpenDialogCallback } = useDialog();

  const api = useUserApi();
  const entityActions = useEntityActions();
  const { t } = useI18n();
  const tagStore = useTagStore();

  const allTags = computed(() => tagStore.tags);

  const items = ref<EntitySummary[]>([]);
  const saving = ref(false);

  const enabled = reactive({
    changeLocation: false,
    addTags: false,
    removeTags: false,
  });

  const newLocation = ref<EntitySummary | null>(null);
  const addTags = ref<string[]>([]);
  const removeTags = ref<string[]>([]);

  const availableToAddTags = ref<TagOut[]>([]);
  const availableToRemoveTags = ref<TagOut[]>([]);

  const intersectTagIds = (items: EntitySummary[]): string[] => {
    if (items.length === 0) return [];
    const counts = new Map<string, number>();
    for (const it of items) {
      const seen = new Set<string>();
      for (const l of it.tags || []) seen.add(l.id);
      for (const id of seen) counts.set(id, (counts.get(id) || 0) + 1);
    }
    return [...counts.entries()].filter(([_, c]) => c === items.length).map(([id]) => id);
  };

  const unionTagIds = (items: EntitySummary[]): string[] => {
    const s = new Set<string>();
    for (const it of items) for (const l of it.tags || []) s.add(l.id);
    return Array.from(s);
  };

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.ItemChangeDetails, params => {
      items.value = params.items;
      enabled.changeLocation = params.changeLocation ?? false;
      enabled.addTags = params.addTags ?? false;
      enabled.removeTags = params.removeTags ?? false;

      if (params.changeLocation && params.items.length > 0) {
        // Prefill the location shared by every selected entity. Summaries carry
        // the same resolved location as GetOne (#1688).
        const firstLocation = params.items[0]!.location;
        if (firstLocation && params.items.every(item => item.location?.id === firstLocation.id)) {
          newLocation.value = firstLocation;
        }
      }

      if (params.addTags && params.items.length > 0) {
        const intersection = intersectTagIds(params.items);
        availableToAddTags.value = allTags.value.filter(l => !intersection.includes(l.id));
      }

      if (params.removeTags && params.items.length > 0) {
        const union = unionTagIds(params.items);
        availableToRemoveTags.value = allTags.value.filter(l => union.includes(l.id));
      }
    });

    onUnmounted(cleanup);
  });

  const resetDialogState = () => {
    closeDialog(DialogID.ItemChangeDetails, true);
    enabled.changeLocation = false;
    enabled.addTags = false;
    enabled.removeTags = false;
    items.value = [];
    addTags.value = [];
    removeTags.value = [];
    availableToAddTags.value = [];
    availableToRemoveTags.value = [];
    saving.value = false;
  };

  const saveOnlinePatch = async (
    frozenItems: EntitySummary[],
    locationId: string | null,
    tagsAdd: string[],
    tagsRemove: string[]
  ) => {
    for (const item of frozenItems) {
      const patch: EntityPatch = { id: item.id };
      if (locationId) {
        patch.parentId = locationId;
      }
      if (enabled.addTags || enabled.removeTags) {
        let currentTags = item.tags.map(l => l.id);
        if (enabled.addTags) {
          currentTags = currentTags.concat(tagsAdd);
        }
        if (enabled.removeTags) {
          currentTags = currentTags.filter(l => !tagsRemove.includes(l));
        }
        patch.tagIds = Array.from(new Set(currentTags));
      }
      const { error, data } = await api.items.patch(item.id, patch);
      if (error) {
        console.error("failed to update item", item.id, data);
        toast.error(t("components.item.view.change_details.failed_to_update_item"));
      }
    }
  };

  const save = async () => {
    const location = newLocation.value;
    const tagsToAdd = [...addTags.value];
    const tagsToRemove = [...removeTags.value];
    if (!items.value.length || (enabled.changeLocation && !location)) {
      return;
    }

    // Freeze the selected UUIDs and their base records at action time.
    const frozenItems = items.value.map(item => JSON.parse(JSON.stringify(item)) as EntitySummary);
    const single = frozenItems.length === 1 ? frozenItems[0]! : null;
    saving.value = true;

    const updateTags = enabled.addTags || enabled.removeTags;
    const updateLocation = enabled.changeLocation;
    let failed = false;

    if (updateTags) {
      if (single) {
        let currentTags = single.tags.map(l => l.id);
        if (enabled.addTags) currentTags = currentTags.concat(tagsToAdd);
        if (enabled.removeTags) currentTags = currentTags.filter(l => !tagsToRemove.includes(l));
        const nextTags = Array.from(new Set(currentTags));
        const outcome = await entityActions.updateEntity(
          single.id,
          { tagIds: nextTags },
          {
            onlineFallback: () => api.items.patch(single.id, { id: single.id, tagIds: nextTags }),
          }
        );
        if (outcome.kind === "failed") {
          failed = true;
          toast.error(t("components.item.view.change_details.failed_to_update_item"));
        } else if (outcome.kind === "online") {
          const response = outcome.result as Awaited<ReturnType<typeof api.items.patch>>;
          if (response.error) {
            failed = true;
            toast.error(t("components.item.view.change_details.failed_to_update_item"));
          }
        }
      } else {
        const outcome = await entityActions.runBatch(
          frozenItems.map(item => item.id),
          { kind: "tags", add: enabled.addTags ? tagsToAdd : [], remove: enabled.removeTags ? tagsToRemove : [] },
          {
            onlineFallback: () =>
              saveOnlinePatch(
                frozenItems,
                null,
                enabled.addTags ? tagsToAdd : [],
                enabled.removeTags ? tagsToRemove : []
              ),
          }
        );
        if (outcome.kind === "failed") {
          failed = true;
          toast.error(t("components.item.view.change_details.failed_to_update_item"));
        } else if (outcome.kind === "queued") {
          toast.success(t("offline.batch.saved_count", { count: outcome.saved }));
        }
      }
    }

    if (updateLocation && location) {
      if (single) {
        const outcome = await entityActions.moveEntity(
          single.id,
          { parentId: location.id },
          {
            onlineFallback: () => api.items.patch(single.id, { id: single.id, parentId: location.id }),
          }
        );
        if (outcome.kind === "failed") {
          failed = true;
          toast.error(t("components.item.view.change_details.failed_to_update_item"));
        } else if (outcome.kind === "online") {
          const response = outcome.result as Awaited<ReturnType<typeof api.items.patch>>;
          if (response.error) {
            failed = true;
            toast.error(t("components.item.view.change_details.failed_to_update_item"));
          }
        }
      } else {
        const outcome = await entityActions.runBatch(
          frozenItems.map(item => item.id),
          { kind: "move", values: { parentId: location.id } },
          {
            onlineFallback: () => saveOnlinePatch(frozenItems, location.id, [], []),
          }
        );
        if (outcome.kind === "failed") {
          failed = true;
          toast.error(t("components.item.view.change_details.failed_to_update_item"));
        } else if (outcome.kind === "queued") {
          toast.success(t("offline.batch.saved_count", { count: outcome.saved }));
        }
      }
    }

    saving.value = false;
    if (!failed) {
      resetDialogState();
    }
  };
</script>

<template>
  <Dialog :dialog-id="DialogID.ItemChangeDetails">
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{{ $t("components.item.view.change_details.title") }}</DialogTitle>
      </DialogHeader>
      <LocationSelector v-if="enabled.changeLocation" v-model="newLocation" />
      <TagSelector
        v-if="enabled.addTags"
        v-model="addTags"
        :tags="availableToAddTags"
        :name="$t('components.item.view.change_details.add_tags')"
      />
      <TagSelector
        v-if="enabled.removeTags"
        v-model="removeTags"
        :tags="availableToRemoveTags"
        :name="$t('components.item.view.change_details.remove_tags')"
      />
      <DialogFooter>
        <Button type="submit" :disabled="saving || (enabled.changeLocation && !newLocation)" @click="save">
          <span v-if="!saving">{{ $t("global.save") }}</span>
          <MdiLoading v-else class="animate-spin" />
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
