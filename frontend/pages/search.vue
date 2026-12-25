<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import { Input } from "~/components/ui/input";
  import type { EntitySummary, EntityTypeSummary, TagSummary, TreeItem } from "~~/lib/api/types/data-contracts";
  import MdiLoading from "~icons/mdi/loading";
  import MdiMagnify from "~icons/mdi/magnify";
  import MdiDelete from "~icons/mdi/delete";
  import { Button } from "@/components/ui/button";
  import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
  import { Label } from "@/components/ui/label";
  import { Switch } from "@/components/ui/switch";
  import { Separator } from "@/components/ui/separator";
  import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
  import BaseContainer from "@/components/Base/Container.vue";
  import SearchFilter from "~/components/Search/Filter.vue";
  import ItemViewSelectable from "~/components/Item/View/Selectable.vue";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineRefresh } from "~/composables/use-offline-view-version";
  import { flattenLocationTree } from "~/composables/use-location-helpers";
  import { defaultEntityTypeIds, entityTypeName } from "~/lib/entity-type-name";
  import type { LocationQuery, LocationQueryRaw } from "vue-router";

  const { t } = useI18n();

  definePageMeta({
    middleware: ["auth"],
  });

  useHead({
    title: () => t("global.items"),
  });

  const searchLocked = ref(false);
  const queryParamsInitialized = ref(false);
  const initialSearch = ref(true);

  const reader = useCollectionReader();
  const loading = useMinLoader(500);
  const items = ref<EntitySummary[]>([]);
  const total = ref(0);

  // Using useRouteQuery directly has two downsides
  // 1. It persists the default value in the query string
  // 2. The ref returned by useRouteQuery updates asynchronously after calling the setter.
  //    This can cause unintuitive behaviors.
  // -> We copy query parameters into separate refs on page load and update the query explicitly via `router.push`.
  type QueryParamValue = string | string[] | number | boolean;
  type QueryRef = Ref<boolean | string | string[] | number, boolean | string | string[] | number>;
  const queryParamDefaultValues: Record<string, QueryParamValue> = {};
  function useOptionalRouteQuery(key: string, defaultValue: string): Ref<string>;
  function useOptionalRouteQuery(key: string, defaultValue: string[]): Ref<string[]>;
  function useOptionalRouteQuery(key: string, defaultValue: number): Ref<number>;
  function useOptionalRouteQuery(key: string, defaultValue: boolean): Ref<boolean>;
  function useOptionalRouteQuery(key: string, defaultValue: QueryParamValue): QueryRef {
    queryParamDefaultValues[key] = defaultValue;
    if (typeof defaultValue === "string") {
      const val = useRouteQuery(key, defaultValue);
      return ref(val.value);
    }
    if (Array.isArray(defaultValue)) {
      const val = useRouteQuery(key, defaultValue);
      return ref(val.value);
    }
    if (typeof defaultValue === "number") {
      const val = useRouteQuery(key, defaultValue);
      return ref(val.value);
    }
    if (typeof defaultValue === "boolean") {
      const val = useRouteQuery(key, defaultValue);
      return ref(val.value);
    }

    throw Error(`Invalid query value type ${typeof defaultValue}`);
  }

  const page1 = useOptionalRouteQuery("page", 1);

  const page = computed({
    get: () => page1.value,
    set: value => {
      page1.value = value;
    },
  });

  const query = useOptionalRouteQuery("q", "");
  const includeArchived = useOptionalRouteQuery("archived", false);
  const fieldSelector = useOptionalRouteQuery("fieldSelector", false);
  const negateTags = useOptionalRouteQuery("negateTags", false);
  const matchAllTags = useOptionalRouteQuery("matchAllTags", false);
  const onlyWithoutPhoto = useOptionalRouteQuery("onlyWithoutPhoto", false);
  const onlyWithPhoto = useOptionalRouteQuery("onlyWithPhoto", false);
  const orderBy = useOptionalRouteQuery("orderBy", "name");
  const orderDirection = useOptionalRouteQuery("orderDirection", "asc");
  useOptionalRouteQuery("loc", []);
  useOptionalRouteQuery("tag", []);
  useOptionalRouteQuery("entityTypeIds", []);

  const preferences = useViewPreferences();
  const pageSize = computed(() => preferences.value.itemsPerTablePage);

  const route = useRoute();
  const router = useRouter();

  const locationOptions = ref<EntitySummary[]>([]);
  const tagOptions = ref<TagSummary[]>([]);
  const entityTypeOptions = ref<EntityTypeSummary[]>([]);
  const locationTree = ref<TreeItem[]>([]);
  const allFields = ref<string[]>([]);

  const locationFlatTree = computed(() => flattenLocationTree(locationTree.value));
  const locations = computed(() => locationOptions.value);
  const tags = computed(() => tagOptions.value);
  const entityTypes = computed(() => entityTypeOptions.value);
  const defaultTypeIds = computed(() => defaultEntityTypeIds(entityTypeOptions.value));

  function entityTypeOptionLabel(option: { id: string; name: string }) {
    const type = entityTypeOptions.value.find(candidate => candidate.id === option.id);
    return type ? entityTypeName(type, defaultTypeIds.value, t) : option.name;
  }

  function queryValues(value: LocationQuery[string] | undefined): string[] {
    if (Array.isArray(value)) {
      return value.filter((entry): entry is string => typeof entry === "string");
    }
    return typeof value === "string" && value.length > 0 ? [value] : [];
  }

  function queryBoolean(value: LocationQuery[string] | undefined, fallback: boolean): boolean {
    if (typeof value === "boolean") {
      return value;
    }
    if (typeof value === "string") {
      if (value === "true") return true;
      if (value === "false") return false;
    }
    return fallback;
  }

  function applyQueryState(source: LocationQuery) {
    query.value = typeof source.q === "string" ? source.q : "";
    includeArchived.value = queryBoolean(source.archived, false);
    fieldSelector.value = queryBoolean(source.fieldSelector, false);
    negateTags.value = queryBoolean(source.negateTags, false);
    matchAllTags.value = queryBoolean(source.matchAllTags, false);
    onlyWithoutPhoto.value = queryBoolean(source.onlyWithoutPhoto, false);
    onlyWithPhoto.value = queryBoolean(source.onlyWithPhoto, false);
    orderBy.value = typeof source.orderBy === "string" && source.orderBy ? source.orderBy : "name";
    orderDirection.value = source.orderDirection === "desc" ? "desc" : "asc";
    const rawPage = typeof source.page === "string" ? Number.parseInt(source.page, 10) : Number(source.page);
    page.value = Number.isFinite(rawPage) && rawPage >= 1 ? rawPage : 1;

    const locIds = queryValues(source.loc);
    selectedLocations.value = locationOptions.value.filter(location => locIds.includes(location.id));
    const tagIds = queryValues(source.tag);
    selectedTags.value = tagOptions.value.filter(tag => tagIds.includes(tag.id));
    const typeIds = queryValues(source.entityTypeIds);
    selectedEntityTypes.value = entityTypeOptions.value.filter(type => typeIds.includes(type.id));

    const rawFields = queryValues(source.fields);
    fieldTuples.value = rawFields.map(entry => {
      const index = entry.indexOf("=");
      if (index === -1) {
        return [entry, ""] as [string, string];
      }
      return [entry.slice(0, index), entry.slice(index + 1)] as [string, string];
    });
  }

  async function loadFilterOptions() {
    const [locationsResult, tagsResult, entityTypesResult, treeResult, fieldsResult] = await Promise.all([
      reader.items.getLocations({ filterChildren: false }),
      reader.tags.getAll(),
      reader.entityTypes.getAll(),
      reader.items.getTree({ withItems: false }),
      reader.items.fields.getAll(),
    ]);
    if (!locationsResult.error) {
      locationOptions.value = locationsResult.data ?? [];
    }
    if (!tagsResult.error) {
      tagOptions.value = tagsResult.data ?? [];
    }
    if (!entityTypesResult.error) {
      entityTypeOptions.value = entityTypesResult.data ?? [];
    }
    if (!treeResult.error) {
      locationTree.value = treeResult.data ?? [];
    }
    if (!fieldsResult.error) {
      allFields.value = fieldsResult.data ?? [];
    }
  }

  onMounted(async () => {
    loading.value = true;
    searchLocked.value = true;
    await loadFilterOptions();
    applyQueryState(route.query);
    for (const tuple of fieldTuples.value) {
      if (tuple[0]) {
        await fetchValues(tuple[0]);
      }
    }

    queryParamsInitialized.value = true;
    searchLocked.value = false;
    await search();

    loading.value = false;
    window.scroll({
      top: 0,
      left: 0,
      behavior: "smooth",
    });
  });

  const selectedLocations = ref<EntitySummary[]>([]);
  const selectedTags = ref<TagSummary[]>([]);
  const selectedEntityTypes = ref<EntityTypeSummary[]>([]);

  const locIDs = computed(() => selectedLocations.value.map(l => l.id));
  const tagIDs = computed(() => selectedTags.value.map(l => l.id));
  const entityTypeIDs = computed(() => selectedEntityTypes.value.map(t => t.id));
  const effectiveEntityTypeIDs = computed(() => {
    if (entityTypeIDs.value.length > 0) {
      return entityTypeIDs.value;
    }

    return entityTypes.value.map(t => t.id);
  });

  function parseAssetIDString(d: string) {
    d = d.replace(/"/g, "").replace(/-/g, "");

    const aidInt = parseInt(d);
    if (isNaN(aidInt)) {
      return [-1, false];
    }

    return [aidInt, true];
  }

  const byAssetId = computed(() => query.value?.startsWith("#") || false);
  const parsedAssetId = computed(() => {
    if (!byAssetId.value) {
      return "";
    } else {
      const [aid, valid] = parseAssetIDString(query.value.replace("#", ""));
      if (!valid) {
        return t("items.invalid_asset_id");
      } else {
        return aid;
      }
    }
  });

  const fieldTuples = ref<[string, string][]>([]);
  const fieldValuesCache = ref<Record<string, string[]>>({});

  watch(includeArchived, (newV, oldV) => {
    if (newV !== oldV) {
      search();
    }
  });

  watch(fieldSelector, (newV, oldV) => {
    if (newV === false && oldV === true) {
      fieldTuples.value = [];
    }
  });

  watch(negateTags, (newV, oldV) => {
    if (newV !== oldV) {
      search();
    }
  });

  watch(matchAllTags, (newV, oldV) => {
    if (newV !== oldV) {
      search();
    }
  });

  watch(onlyWithoutPhoto, (newV, oldV) => {
    if (newV && onlyWithPhoto.value) {
      // this triggers the watch on onlyWithPhoto
      onlyWithPhoto.value = false;
    } else if (newV !== oldV) {
      search();
    }
  });

  watch(onlyWithPhoto, (newV, oldV) => {
    if (newV && onlyWithoutPhoto.value) {
      // this triggers the watch on onlyWithoutPhoto
      onlyWithoutPhoto.value = false;
    } else if (newV !== oldV) {
      search();
    }
  });

  watch(orderBy, (newV, oldV) => {
    if (newV !== oldV) {
      search();
    }
  });

  watch(orderDirection, (newV, oldV) => {
    if (newV !== oldV) {
      search();
    }
  });

  watch(
    () => useRoute().query.q,
    (newV, oldV) => {
      if (newV !== oldV) {
        query.value = (newV as string) || "";
      }
    }
  );

  async function fetchValues(field: string): Promise<string[]> {
    if (fieldValuesCache.value[field]) {
      return fieldValuesCache.value[field];
    }

    const { data, error } = await reader.items.fields.getAllValues(field);

    if (error) {
      return [];
    }

    fieldValuesCache.value[field] = data ?? [];

    return fieldValuesCache.value[field];
  }

  async function performSearch(syncRoute: boolean) {
    if (searchLocked.value) {
      return;
    }

    loading.value = true;

    const fields = [];

    for (const t of fieldTuples.value) {
      if (t[0] && t[1]) {
        fields.push(`${t[0]}=${t[1]}`);
      }
    }

    const push_query: Record<string, string | string[] | number | boolean | undefined> = {
      archived: includeArchived.value,
      fieldSelector: fieldSelector.value,
      negateTags: negateTags.value,
      matchAllTags: matchAllTags.value,
      onlyWithoutPhoto: onlyWithoutPhoto.value,
      onlyWithPhoto: onlyWithPhoto.value,
      orderBy: orderBy.value,
      orderDirection: orderDirection.value,
      page: page.value,
      q: query.value,
      loc: locIDs.value,
      tag: tagIDs.value,
      entityTypeIds: entityTypeIDs.value,
      fields: fields,
    };

    for (const key in push_query) {
      const val = push_query[key];
      const defaultVal = queryParamDefaultValues[key];
      if (
        (Array.isArray(val) &&
          Array.isArray(defaultVal) &&
          val.length == defaultVal.length &&
          val.every(v => (defaultVal as string[]).includes(v))) ||
        val === queryParamDefaultValues[key]
      ) {
        push_query[key] = undefined;
      }

      // Empirically seen to be unnecessary but according to router.push types,
      // booleans are not supported. This might be more stable.
      if (typeof push_query[key] === "boolean") {
        push_query[key] = String(val);
      }
    }

    if (syncRoute) {
      await router.push({ query: push_query as LocationQueryRaw });
    }

    const { data, error } = await reader.items.getAll({
      q: query.value || "",
      parentIds: locIDs.value,
      entityTypeIds: effectiveEntityTypeIDs.value,
      tags: tagIDs.value,
      negateTags: negateTags.value,
      matchAllTags: matchAllTags.value,
      onlyWithoutPhoto: onlyWithoutPhoto.value,
      onlyWithPhoto: onlyWithPhoto.value,
      includeArchived: includeArchived.value,
      page: page.value,
      pageSize: pageSize.value,
      orderBy: orderBy.value,
      orderDirection: orderDirection.value,
      fields,
    });

    function resetItems() {
      page.value = Math.max(1, page.value - 1);
      loading.value = false;
      total.value = 0;
      items.value = [];
    }

    if (error) {
      resetItems();
      toast.error(t("items.toast.failed_search_items"));
      return;
    }

    if (!data.items || data.items.length === 0) {
      resetItems();
      return;
    }

    total.value = data.total;
    items.value = data.items;

    loading.value = false;
    initialSearch.value = false;
  }

  async function search() {
    await performSearch(true);
  }

  useOfflineRefresh(
    () => performSearch(false),
    () => queryParamsInitialized.value && !searchLocked.value && reader.getMode() !== "online"
  );

  watchDebounced([page, pageSize, query, selectedTags, selectedLocations, selectedEntityTypes], search, {
    debounce: 250,
    maxWait: 1000,
  });

  async function submit() {
    // Set URL Params
    const fields = [];
    for (const t of fieldTuples.value) {
      if (t[0] && t[1]) {
        fields.push(`${t[0]}=${t[1]}`);
      }
    }

    // Reset Pagination
    page.value = 1;

    // Perform Search
    await search();
  }

  async function reset() {
    // Set URL Params
    const fields = [];
    for (const t of fieldTuples.value) {
      if (t[0] && t[1]) {
        fields.push(`${t[0]}=${t[1]}`);
      }
    }

    await search();
  }

  const pagination = proxyRefs({
    page,
    pageSize,
    totalSize: total,
    setPage: (newPage: number) => {
      page.value = newPage;
    },
  });

  // saved search

  const savedSearchName = ref("");

  function saveCurrentSearch() {
    const name = savedSearchName.value.trim();
    if (!name) {
      toast.error(t("items.toast.saved_search_name_required")); // TODO: add this translation
      return;
    }

    preferences.value.savedSearches.push({
      name,
      query: JSON.stringify(route.query),
      id: crypto.randomUUID(),
    });

    savedSearchName.value = "";
    toast.success(t("items.toast.saved_search_saved")); // TODO: add this translation
  }

  function deleteSavedSearch(id: string) {
    const index = preferences.value.savedSearches.findIndex(s => s.id === id);
    if (index !== -1) {
      preferences.value.savedSearches.splice(index, 1);
      toast.success(t("items.toast.saved_search_deleted")); // TODO: add this translation
    }
  }

  async function applySavedSearch(id: string) {
    const savedSearch = preferences.value.savedSearches.find(s => s.id === id);
    if (!savedSearch) {
      return;
    }

    const queryObj = JSON.parse(savedSearch.query) as LocationQueryRaw;
    searchLocked.value = true;
    await router.push({ query: queryObj });
    applyQueryState(router.currentRoute.value.query);
    for (const tuple of fieldTuples.value) {
      if (tuple[0]) {
        await fetchValues(tuple[0]);
      }
    }
    searchLocked.value = false;
    await search();
  }
</script>

<template>
  <BaseContainer>
    <div v-if="locations && tags">
      <div class="flex flex-wrap items-end gap-4 md:flex-nowrap">
        <div class="w-full">
          <Input
            v-model:model-value="query"
            :placeholder="$t('global.search')"
            :aria-label="$t('global.search')"
            class="h-12"
          />
          <div v-if="byAssetId" class="pl-2 pt-2 text-sm">
            <p>{{ $t("items.query_id", { id: parsedAssetId }) }}</p>
          </div>
        </div>
        <Button class="mb-auto h-12 w-full md:w-auto" @click.prevent="submit">
          <MdiLoading v-if="loading" class="animate-spin" />
          <MdiMagnify v-else />
          {{ $t("global.search") }}
        </Button>
      </div>

      <div class="flex w-full flex-wrap gap-2 py-2 md:flex-nowrap">
        <SearchFilter v-model="selectedLocations" :label="$t('global.locations')" :options="locationFlatTree" />
        <SearchFilter v-model="selectedTags" :label="$t('global.tags')" :options="tags" />
        <SearchFilter
          v-model="selectedEntityTypes"
          :label="$t('global.entity_types')"
          :options="entityTypes"
          :option-label="entityTypeOptionLabel"
        />
        <Popover>
          <PopoverTrigger as-child>
            <Button size="sm" variant="outline"> {{ $t("items.options") }}</Button>
          </PopoverTrigger>
          <PopoverContent class="z-40 flex flex-col gap-2">
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="includeArchived" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.include_archive") }} </span>
            </Label>
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="fieldSelector" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.field_selector") }} </span>
            </Label>
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="negateTags" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.negate_tags") }} </span>
            </Label>
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="matchAllTags" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.match_all_tags") }} </span>
            </Label>
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="onlyWithoutPhoto" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.only_without_photo") }} </span>
            </Label>
            <Label class="flex cursor-pointer items-center">
              <Switch v-model="onlyWithPhoto" class="ml-auto" />
              <div class="grow" />
              <span class="text-right"> {{ $t("items.only_with_photo") }} </span>
            </Label>
            <Label class="flex cursor-pointer flex-col gap-2">
              <span class="text-right">
                <span class="text-right"> {{ $t("items.order_by") }} </span>
              </span>

              <Select v-model="orderBy">
                <SelectTrigger>
                  <SelectValue :placeholder="$t('items.order_by')" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="name"> {{ $t("items.name") }} </SelectItem>
                  <SelectItem value="createdAt"> {{ $t("items.created_at") }} </SelectItem>
                  <SelectItem value="updatedAt"> {{ $t("items.updated_at") }} </SelectItem>
                  <SelectItem value="assetId"> {{ $t("items.asset_id") }} </SelectItem>
                  <SelectItem value="purchasePrice"> {{ $t("items.purchase_price") }} </SelectItem>
                  <SelectItem value="location"> {{ $t("items.location") }} </SelectItem>
                  <SelectItem value="quantity"> {{ $t("items.quantity") }} </SelectItem>
                  <SelectItem value="insured"> {{ $t("items.insured") }} </SelectItem>
                  <SelectItem value="archived"> {{ $t("items.archived") }} </SelectItem>
                </SelectContent>
              </Select>
            </Label>
            <Select v-model="orderDirection">
              <SelectTrigger>
                <SelectValue :placeholder="$t('items.order_direction')" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="asc"> {{ $t("items.asc") }} </SelectItem>
                <SelectItem value="desc"> {{ $t("items.desc") }} </SelectItem>
              </SelectContent>
            </Select>

            <Separator />
            <Button @click="reset"> {{ $t("items.reset_search") }} </Button>
          </PopoverContent>
        </Popover>
        <div class="grow" />
        <Popover>
          <PopoverTrigger as-child>
            <Button size="sm" variant="outline"> {{ $t("items.saved_searches") }}</Button>
          </PopoverTrigger>
          <PopoverContent class="z-40 w-[325px]" align="end">
            <p class="text-base">{{ $t("items.saved_searches") }}</p>
            <div class="mt-2 flex flex-col gap-1">
              <div v-for="saved in preferences.savedSearches" :key="saved.id" class="flex items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-9 grow justify-start truncate"
                  @click="applySavedSearch(saved.id)"
                >
                  {{ saved.name }}
                </Button>
                <Button variant="destructive" size="icon" @click="deleteSavedSearch(saved.id)">
                  <MdiDelete />
                </Button>
              </div>
              <p v-if="preferences.savedSearches.length === 0" class="text-sm text-muted-foreground">
                {{ $t("items.no_saved_searches") }}
              </p>
            </div>
            <Separator class="my-2" />
            <div class="flex items-center gap-2">
              <Input
                v-model="savedSearchName"
                :placeholder="$t('items.saved_search_name')"
                @keydown.enter="saveCurrentSearch"
              />
              <Button class="h-10" @click="saveCurrentSearch"> {{ $t("global.save") }} </Button>
            </div>
          </PopoverContent>
        </Popover>
        <Popover>
          <PopoverTrigger as-child>
            <Button size="sm" variant="outline"> {{ $t("items.tips") }}</Button>
          </PopoverTrigger>
          <PopoverContent class="z-40 w-[325px]" align="end">
            <p class="text-base">{{ $t("items.tips_sub") }}</p>
            <ul class="mt-1 list-disc pl-6 text-sm">
              <li>
                {{ $t("items.tip_1") }}
              </li>
              <li>
                {{ $t("items.tip_2") }}
              </li>
              <li>
                {{ $t("items.tip_3") }}
              </li>
              <li>
                {{ $t("items.tip_4") }}
              </li>
            </ul>
          </PopoverContent>
        </Popover>
      </div>
      <div v-if="fieldSelector" class="flex flex-col gap-2 pb-2">
        <p>{{ $t("items.custom_fields") }}</p>
        <div v-for="(f, idx) in fieldTuples" :key="idx" class="flex flex-wrap gap-2">
          <div class="flex w-full flex-col gap-1 md:w-auto md:grow">
            <Label> {{ $t("items.field") }} </Label>
            <Select v-model="fieldTuples[idx]![0]" @update:model-value="fetchValues(f[0])">
              <SelectTrigger>
                <SelectValue :placeholder="$t('items.select_field')" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="field in allFields" :key="field" :value="field"> {{ field }} </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div class="flex w-full flex-col gap-1 md:w-auto md:grow">
            <Label> {{ $t("items.field_value") }} </Label>
            <Select v-model="fieldTuples[idx]![1]">
              <SelectTrigger>
                <SelectValue :placeholder="$t('items.select_value')" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="value in fieldValuesCache[f[0]]" :key="value" :value="value">
                  {{ value }}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <Button variant="destructive" type="button" size="icon" class="my-auto" @click="fieldTuples.splice(idx, 1)">
            <MdiDelete />
          </Button>
        </div>
        <Button type="button" size="sm" class="mt-2" @click="() => fieldTuples.push(['', ''])">
          {{ $t("items.add") }}
        </Button>
      </div>
    </div>

    <section>
      <ItemViewSelectable
        :title="$t('global.results')"
        :items="items"
        :location-flat-tree="locationFlatTree"
        :pagination="pagination"
        disable-sort
        quantity-on-cover
        @refresh="async () => search()"
      />
    </section>
  </BaseContainer>
</template>
