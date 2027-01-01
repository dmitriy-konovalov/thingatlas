<script setup lang="ts">
  import { computed, onBeforeUnmount, ref, watch } from "vue";
  import type { Component } from "vue";
  import { useI18n } from "vue-i18n";
  import type { EntityHistoryEvent, EntityHistoryPage } from "~~/lib/api/types/data-contracts";
  import type { EntityHistoryQuery } from "~~/lib/api/types/non-generated";
  import { DEFAULT_OFFLINE_HISTORY_WINDOW, type OfflineSnapshotHistoryWindow } from "~~/lib/offline/types";
  import { Badge } from "@/components/ui/badge";
  import { Button, ButtonGroup } from "@/components/ui/button";
  import { Skeleton } from "@/components/ui/skeleton";
  import DateTime from "~/components/global/DateTime.vue";
  import HistoryValue from "~/components/Entity/HistoryValue.vue";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineRefresh } from "~/composables/use-offline-view-version";
  import {
    HISTORY_FILTERS,
    groupHistoryEvents,
    historyCreatedDetails,
    historyFieldLabel,
    historyKindTranslationKey,
    historyMovedPayload,
    historyPlacementShowsParent,
    historySourceTranslationKey,
    historyUpdatedPayload,
    mergeHistoryEvents,
    normalizeHistorySource,
    type HistoryChange,
    type HistoryFilter,
    type HistoryGroup,
    type HistoryPlacement,
  } from "~/lib/entity-history";
  import MdiAccountOutline from "~icons/mdi/account-outline";
  import MdiAlertCircleOutline from "~icons/mdi/alert-circle-outline";
  import MdiApi from "~icons/mdi/api";
  import MdiArrowDown from "~icons/mdi/arrow-down";
  import MdiArrowRight from "~icons/mdi/arrow-right";
  import MdiCellphone from "~icons/mdi/cellphone";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiCogOutline from "~icons/mdi/cog-outline";
  import MdiContentCopy from "~icons/mdi/content-copy";
  import MdiHistory from "~icons/mdi/history";
  import MdiMapMarkerOutline from "~icons/mdi/map-marker-outline";
  import MdiPackageVariantClosed from "~icons/mdi/package-variant-closed";
  import MdiPencilOutline from "~icons/mdi/pencil-outline";
  import MdiPlusCircleOutline from "~icons/mdi/plus-circle-outline";
  import MdiRefresh from "~icons/mdi/refresh";
  import MdiRobotOutline from "~icons/mdi/robot-outline";
  import MdiSwapHorizontal from "~icons/mdi/swap-horizontal";
  import MdiTrayArrowDown from "~icons/mdi/tray-arrow-down";
  import MdiWeb from "~icons/mdi/web";

  const props = defineProps<{
    entityId: string;
  }>();

  const { t } = useI18n();
  const reader = useCollectionReader();

  const filterOptions = HISTORY_FILTERS;

  const KIND_META: Record<string, { icon: Component; tone: string }> = {
    created: { icon: MdiPlusCircleOutline, tone: "bg-primary/10 text-primary" },
    moved: { icon: MdiSwapHorizontal, tone: "bg-primary/10 text-primary" },
    updated: { icon: MdiPencilOutline, tone: "bg-accent text-accent-foreground" },
    imported: { icon: MdiTrayArrowDown, tone: "bg-muted text-foreground" },
    duplicated: { icon: MdiContentCopy, tone: "bg-muted text-foreground" },
  };

  const SOURCE_ICONS: Record<string, Component> = {
    web: MdiWeb,
    api: MdiApi,
    mcp: MdiRobotOutline,
    app: MdiCellphone,
    import: MdiTrayArrowDown,
    system: MdiCogOutline,
  };

  const filter = ref<HistoryFilter>("all");
  const events = ref<EntityHistoryEvent[]>([]);
  const nextCursor = ref<string | null>(null);
  const loading = ref(true);
  const loadingMore = ref(false);
  const error = ref(false);
  const loadMoreError = ref(false);
  const offlineHistory = ref(false);
  const historyAvailable = ref(true);
  const historyWindow = ref<OfflineSnapshotHistoryWindow | null>(null);
  let requestSequence = 0;
  let infoSequence = 0;

  async function loadHistoryInfo(): Promise<void> {
    const sequence = ++infoSequence;
    try {
      const info = await reader.history.info();
      if (sequence !== infoSequence) {
        return;
      }
      offlineHistory.value = info.offline;
      historyAvailable.value = info.available;
      historyWindow.value = info.window;
    } catch {
      if (sequence !== infoSequence) {
        return;
      }
      offlineHistory.value = false;
      historyAvailable.value = true;
      historyWindow.value = null;
    }
  }

  type HistoryRequestResult =
    { stale: true } | { stale: false; ok: true; data: EntityHistoryPage } | { stale: false; ok: false };

  async function requestHistory(query: EntityHistoryQuery, sequence: number): Promise<HistoryRequestResult> {
    try {
      const result = await reader.history.get(props.entityId, query);
      if (sequence !== requestSequence) {
        return { stale: true };
      }
      if (result.error) {
        return { stale: false, ok: false };
      }
      return { stale: false, ok: true, data: result.data };
    } catch {
      return sequence !== requestSequence ? { stale: true } : { stale: false, ok: false };
    }
  }

  async function loadFirstPage(): Promise<void> {
    const sequence = ++requestSequence;
    loading.value = true;
    loadingMore.value = false;
    error.value = false;
    loadMoreError.value = false;
    events.value = [];
    nextCursor.value = null;

    const [result] = await Promise.all([requestHistory({ kind: filter.value }, sequence), loadHistoryInfo()]);
    if (result.stale) {
      return;
    }
    if (!result.ok) {
      error.value = true;
    } else {
      events.value = mergeHistoryEvents([], result.data?.items ?? []);
      nextCursor.value = result.data?.nextCursor ?? null;
    }
    loading.value = false;
  }

  async function loadMore(): Promise<void> {
    const cursor = nextCursor.value;
    if (!cursor || loadingMore.value || loading.value) {
      return;
    }
    const sequence = requestSequence;
    loadingMore.value = true;
    loadMoreError.value = false;

    const result = await requestHistory({ kind: filter.value, cursor }, sequence);
    if (result.stale) {
      return;
    }
    if (!result.ok) {
      loadMoreError.value = true;
    } else {
      events.value = mergeHistoryEvents(events.value, result.data?.items ?? []);
      nextCursor.value = result.data?.nextCursor ?? null;
    }
    loadingMore.value = false;
  }

  function setFilter(next: HistoryFilter): void {
    if (filter.value === next) {
      return;
    }
    filter.value = next;
  }

  watch(
    [() => props.entityId, filter],
    () => {
      void loadFirstPage();
    },
    { immediate: true }
  );

  useOfflineRefresh(
    () => loadFirstPage(),
    () => reader.getMode() !== "online"
  );

  onBeforeUnmount(() => {
    requestSequence += 1;
    infoSequence += 1;
  });

  const groups = computed<HistoryGroup[]>(() => groupHistoryEvents(events.value));
  const showOnlineOnlyNotice = computed(() => offlineHistory.value && !historyAvailable.value);
  const offlineWindowMonths = computed(() => historyWindow.value?.months ?? DEFAULT_OFFLINE_HISTORY_WINDOW.months);
  const showOfflineWindowNotice = computed(
    () =>
      offlineHistory.value &&
      historyAvailable.value &&
      (historyWindow.value?.truncated === true || offlineWindowMonths.value > 0)
  );

  function eventKindLabel(kind: string): string {
    return t(historyKindTranslationKey(kind));
  }

  function eventKindIcon(kind: string): Component {
    return KIND_META[kind]?.icon ?? MdiHistory;
  }

  function eventKindTone(kind: string): string {
    return KIND_META[kind]?.tone ?? "bg-muted text-muted-foreground";
  }

  function sourceLabel(source: string): string {
    return t(historySourceTranslationKey(source));
  }

  function sourceIcon(source: string): Component {
    return SOURCE_ICONS[normalizeHistorySource(source)] ?? MdiCogOutline;
  }

  function groupSource(group: HistoryGroup): string {
    return normalizeHistorySource(group.events[0]?.source ?? "system");
  }

  function groupActor(group: HistoryGroup): string {
    return group.events[0]?.actor.name ?? "";
  }

  function eventHasDifferentMeta(group: HistoryGroup, event: EntityHistoryEvent): boolean {
    const first = group.events[0];
    return Boolean(
      first &&
      (normalizeHistorySource(first.source) !== normalizeHistorySource(event.source) ||
        first.actor.name !== event.actor.name ||
        first.actor.id !== event.actor.id ||
        first.actor.kind !== event.actor.kind)
    );
  }

  function fieldLabel(change: HistoryChange): string {
    return historyFieldLabel(change.key, change.label, t);
  }

  function changes(event: EntityHistoryEvent): HistoryChange[] {
    return historyUpdatedPayload(event).changes;
  }

  function moveSides(
    event: EntityHistoryEvent
  ): Array<{ key: "from" | "to"; label: string; placement: HistoryPlacement }> {
    const payload = historyMovedPayload(event);
    return [
      { key: "from", label: t("history.move.from"), placement: payload.from },
      { key: "to", label: t("history.move.to"), placement: payload.to },
    ];
  }

  function isImplicitMove(event: EntityHistoryEvent): boolean {
    return historyMovedPayload(event).implicit;
  }

  function implicitCauseName(event: EntityHistoryEvent): string | null {
    const payload = historyMovedPayload(event);
    return payload.implicit ? (payload.causeEntity?.name ?? null) : null;
  }

  function createdDetailRows(event: EntityHistoryEvent): Array<{ key: string; label: string; value: string }> {
    const labelKeys: Record<string, string> = {
      location: "history.placement.location",
      parent: "history.placement.parent",
      sourceEntity: "history.created.source_entity",
    };
    return historyCreatedDetails(event).map(detail => ({
      key: detail.key,
      label: t(labelKeys[detail.key] ?? "history.created.source_entity"),
      value: detail.ref?.name ?? t("history.value.not_set"),
    }));
  }
</script>

<template>
  <section class="min-w-0 space-y-4" data-testid="entity-history" :aria-busy="loading">
    <h2 class="sr-only">{{ $t("history.title") }}</h2>

    <div
      v-if="showOnlineOnlyNotice"
      role="status"
      class="flex items-start gap-3 rounded-xl border bg-muted/40 px-4 py-3 text-sm"
      data-testid="history-online-only"
    >
      <span class="flex size-8 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground">
        <MdiCloudOffOutline class="size-4" aria-hidden="true" />
      </span>
      <div class="min-w-0 space-y-0.5">
        <p class="font-medium text-foreground">{{ $t("history.offline.online_only_title") }}</p>
        <p class="leading-relaxed text-muted-foreground">{{ $t("history.offline.online_only") }}</p>
      </div>
    </div>

    <header v-if="!showOnlineOnlyNotice" class="min-w-0 overflow-x-auto pb-0.5">
      <ButtonGroup class="whitespace-nowrap" role="group" :aria-label="$t('history.filter.label')">
        <Button
          v-for="option in filterOptions"
          :key="option"
          size="sm"
          class="h-9"
          :variant="filter === option ? 'default' : 'outline'"
          :aria-pressed="filter === option"
          :data-testid="`history-filter-${option}`"
          @click="setFilter(option)"
        >
          {{ $t(`history.filter.${option}`) }}
        </Button>
      </ButtonGroup>
    </header>

    <div
      v-if="loading && !showOnlineOnlyNotice"
      class="space-y-4"
      role="status"
      aria-live="polite"
      data-testid="history-loading"
    >
      <span class="sr-only">{{ $t("history.state.loading") }}</span>
      <div v-for="index in 3" :key="index" class="rounded-xl border bg-card p-4 shadow-sm sm:p-5">
        <Skeleton class="h-4 w-40 motion-reduce:animate-none" />
        <Skeleton class="mt-3 h-3 w-2/3 motion-reduce:animate-none" />
        <Skeleton class="mt-2 h-3 w-1/2 motion-reduce:animate-none" />
      </div>
    </div>

    <div
      v-else-if="error"
      role="alert"
      class="flex flex-col gap-3 rounded-xl border border-destructive/40 bg-destructive/10 p-4 text-sm sm:flex-row sm:items-center"
      data-testid="history-error"
    >
      <MdiAlertCircleOutline class="size-5 shrink-0 text-destructive" aria-hidden="true" />
      <div class="min-w-0 flex-1 space-y-0.5">
        <p class="font-medium">{{ $t("history.state.error_title") }}</p>
        <p class="text-muted-foreground">{{ $t("history.state.error_description") }}</p>
      </div>
      <Button
        size="sm"
        variant="outline"
        class="w-full shrink-0 sm:w-auto"
        data-testid="history-retry"
        @click="loadFirstPage"
      >
        <MdiRefresh />
        {{ $t("history.state.retry") }}
      </Button>
    </div>

    <div
      v-else-if="groups.length === 0 && !showOnlineOnlyNotice"
      class="flex flex-col items-center gap-3 rounded-xl border border-dashed bg-card px-4 py-10 text-center"
      data-testid="history-empty"
    >
      <div class="flex size-12 items-center justify-center rounded-full bg-muted text-muted-foreground">
        <MdiHistory class="size-6" aria-hidden="true" />
      </div>
      <div class="max-w-md space-y-1">
        <p class="font-medium">
          {{ filter === "all" ? $t("history.state.empty_title") : $t("history.state.empty_filtered_title") }}
        </p>
        <p class="text-sm text-muted-foreground">
          {{
            filter === "all" ? $t("history.state.empty_description") : $t("history.state.empty_filtered_description")
          }}
        </p>
      </div>
      <Button
        v-if="filter !== 'all'"
        size="sm"
        variant="outline"
        data-testid="history-show-all"
        @click="setFilter('all')"
      >
        {{ $t("history.state.show_all") }}
      </Button>
    </div>

    <template v-else-if="!showOnlineOnlyNotice">
      <ol class="relative space-y-4" data-testid="history-timeline">
        <span
          class="pointer-events-none absolute inset-y-4 left-3 w-px -translate-x-1/2 bg-border"
          aria-hidden="true"
        ></span>
        <li
          v-for="group in groups"
          :key="group.revisionId"
          class="relative pl-7 sm:pl-9"
          data-testid="history-group"
          :data-revision-id="group.revisionId"
        >
          <span
            class="absolute left-0 top-3 flex size-6 items-center justify-center rounded-full border bg-card shadow-sm"
            aria-hidden="true"
          >
            <span class="size-2 rounded-full bg-primary"></span>
          </span>

          <article class="min-w-0 rounded-xl border bg-card p-4 shadow-sm sm:p-5">
            <header class="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted-foreground">
              <time :datetime="group.occurredAt" class="font-medium tabular-nums text-foreground/80">
                <DateTime :date="group.occurredAt" format="long" datetime-type="datetime" />
              </time>
              <span
                class="inline-flex min-w-0 items-center gap-1"
                data-testid="history-actor"
                :title="$t('history.actor')"
              >
                <MdiAccountOutline class="size-3.5 shrink-0" aria-hidden="true" />
                <span class="sr-only">{{ $t("history.actor") }}:</span>
                <span class="break-words">{{ groupActor(group) }}</span>
              </span>
              <Badge
                variant="outline"
                class="gap-1 font-normal"
                data-testid="history-source"
                :data-source="groupSource(group)"
                :title="$t('history.source.label')"
              >
                <component :is="sourceIcon(groupSource(group))" class="size-3.5" aria-hidden="true" />
                <span class="sr-only">{{ $t("history.source.label") }}:</span>
                {{ sourceLabel(groupSource(group)) }}
              </Badge>
            </header>

            <div class="mt-3 space-y-4">
              <section
                v-for="event in group.events"
                :key="event.id"
                class="min-w-0"
                data-testid="history-event"
                :data-kind="event.kind"
                :data-source="normalizeHistorySource(event.source)"
              >
                <div class="flex items-start gap-2.5">
                  <span
                    class="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-md"
                    :class="eventKindTone(event.kind)"
                    aria-hidden="true"
                  >
                    <component :is="eventKindIcon(event.kind)" class="size-4" />
                  </span>

                  <div class="min-w-0 flex-1 space-y-2">
                    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <h3 class="text-sm font-semibold leading-5">{{ eventKindLabel(event.kind) }}</h3>
                      <template v-if="eventHasDifferentMeta(group, event)">
                        <span
                          class="inline-flex min-w-0 items-center gap-1 text-xs text-muted-foreground"
                          :title="$t('history.actor')"
                        >
                          <MdiAccountOutline class="size-3.5 shrink-0" aria-hidden="true" />
                          <span class="sr-only">{{ $t("history.actor") }}:</span>
                          <span class="break-words">{{ event.actor.name }}</span>
                        </span>
                        <Badge
                          variant="outline"
                          class="gap-1 font-normal"
                          :data-source="normalizeHistorySource(event.source)"
                          :title="$t('history.source.label')"
                        >
                          <component :is="sourceIcon(event.source)" class="size-3.5" aria-hidden="true" />
                          <span class="sr-only">{{ $t("history.source.label") }}:</span>
                          {{ sourceLabel(event.source) }}
                        </Badge>
                      </template>
                    </div>

                    <template v-if="event.kind === 'moved'">
                      <div
                        class="grid gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-center sm:gap-3"
                        data-testid="history-move"
                      >
                        <template v-for="(side, index) in moveSides(event)" :key="side.key">
                          <div class="min-w-0" :data-testid="`history-move-${side.key}`">
                            <div class="text-xs font-medium text-muted-foreground">{{ side.label }}</div>
                            <dl class="mt-1.5 space-y-1 text-sm">
                              <div
                                class="flex min-w-0 flex-wrap items-baseline gap-x-1.5"
                                :data-testid="`history-move-${side.key}-location`"
                              >
                                <MdiMapMarkerOutline
                                  class="size-4 shrink-0 self-center text-muted-foreground"
                                  aria-hidden="true"
                                />
                                <dt class="text-xs text-muted-foreground">{{ $t("history.placement.location") }}</dt>
                                <dd
                                  class="min-w-0 break-words font-medium"
                                  :class="{ 'text-muted-foreground': !side.placement.location }"
                                >
                                  {{ side.placement.location?.name ?? $t("history.value.not_set") }}
                                </dd>
                              </div>
                              <div
                                v-if="historyPlacementShowsParent(side.placement)"
                                class="flex min-w-0 flex-wrap items-baseline gap-x-1.5"
                                :data-testid="`history-move-${side.key}-parent`"
                              >
                                <MdiPackageVariantClosed
                                  class="size-4 shrink-0 self-center text-muted-foreground"
                                  aria-hidden="true"
                                />
                                <dt class="text-xs text-muted-foreground">{{ $t("history.placement.parent") }}</dt>
                                <dd
                                  class="min-w-0 break-words font-medium"
                                  :class="{ 'text-muted-foreground': !side.placement.parent }"
                                >
                                  {{ side.placement.parent?.name ?? $t("history.value.not_set") }}
                                </dd>
                              </div>
                            </dl>
                          </div>
                          <div
                            v-if="index === 0"
                            class="flex items-center justify-center text-muted-foreground"
                            aria-hidden="true"
                          >
                            <MdiArrowRight class="hidden size-5 sm:block" />
                            <MdiArrowDown class="size-5 sm:hidden" />
                          </div>
                        </template>
                      </div>

                      <div v-if="isImplicitMove(event)" class="flex flex-wrap items-center gap-1.5 text-xs">
                        <Badge variant="secondary" class="gap-1 font-normal" data-testid="history-implicit-badge">
                          <MdiSwapHorizontal class="size-3.5" aria-hidden="true" />
                          {{ $t("history.move.implicit") }}
                        </Badge>
                        <span v-if="implicitCauseName(event)" class="min-w-0 break-words text-muted-foreground">
                          {{ $t("history.move.cause", { name: implicitCauseName(event) }) }}
                        </span>
                      </div>
                    </template>

                    <template v-else-if="event.kind === 'updated'">
                      <dl
                        v-if="changes(event).length > 0"
                        class="divide-y divide-border/60"
                        data-testid="history-changes"
                      >
                        <div
                          v-for="change in changes(event)"
                          :key="change.key"
                          class="grid gap-1.5 py-2.5 first:pt-0 last:pb-0 sm:grid-cols-[minmax(8rem,11rem)_minmax(0,1fr)] sm:gap-4"
                          data-testid="history-change"
                          :data-field-key="change.key"
                        >
                          <dt
                            class="min-w-0 break-words text-xs font-medium text-muted-foreground sm:text-sm sm:text-foreground"
                          >
                            {{ fieldLabel(change) }}
                          </dt>
                          <dd class="min-w-0 text-sm">
                            <div
                              class="grid gap-1.5 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-start sm:gap-2"
                            >
                              <div
                                class="min-w-0 rounded-md border border-border/60 bg-muted/40 px-2.5 py-1.5"
                                data-testid="history-change-old"
                              >
                                <div class="text-[11px] font-medium leading-4 text-muted-foreground">
                                  {{ $t("history.change.before") }}
                                </div>
                                <div class="mt-0.5 min-w-0 break-words">
                                  <HistoryValue :field-key="change.key" :value="change.old" />
                                </div>
                              </div>
                              <MdiArrowRight
                                class="mx-auto size-4 rotate-90 self-center text-muted-foreground sm:mt-4 sm:rotate-0"
                                aria-hidden="true"
                              />
                              <div
                                class="min-w-0 rounded-md border border-primary/25 bg-primary/5 px-2.5 py-1.5"
                                data-testid="history-change-new"
                              >
                                <div class="text-[11px] font-medium leading-4 text-muted-foreground">
                                  {{ $t("history.change.after") }}
                                </div>
                                <div class="mt-0.5 min-w-0 break-words">
                                  <HistoryValue :field-key="change.key" :value="change.new" />
                                </div>
                              </div>
                            </div>
                          </dd>
                        </div>
                      </dl>
                    </template>

                    <template v-else>
                      <dl
                        v-if="createdDetailRows(event).length > 0"
                        class="grid gap-1.5 rounded-lg border border-border/70 bg-muted/20 p-3 text-sm sm:grid-cols-2"
                        data-testid="history-created-details"
                      >
                        <div
                          v-for="row in createdDetailRows(event)"
                          :key="row.key"
                          class="flex min-w-0 flex-wrap items-baseline gap-x-1.5"
                          :data-testid="`history-created-${row.key}`"
                        >
                          <dt class="text-xs text-muted-foreground">{{ row.label }}</dt>
                          <dd class="min-w-0 break-words font-medium">{{ row.value }}</dd>
                        </div>
                      </dl>
                    </template>
                  </div>
                </div>
              </section>
            </div>
          </article>
        </li>
      </ol>

      <div v-if="nextCursor" class="flex flex-col items-center gap-2">
        <p v-if="loadMoreError" role="alert" class="text-sm text-destructive" data-testid="history-load-more-error">
          {{ $t("history.state.load_more_error") }}
        </p>
        <Button
          size="sm"
          variant="outline"
          class="w-full sm:w-auto"
          :disabled="loadingMore"
          data-testid="history-load-more"
          @click="loadMore"
        >
          <MdiRefresh v-if="loadMoreError" class="size-4" />
          <span
            v-if="loadingMore"
            class="size-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
            aria-hidden="true"
          ></span>
          {{
            loadingMore
              ? $t("history.state.loading_more")
              : loadMoreError
                ? $t("history.state.retry")
                : $t("history.state.load_more")
          }}
        </Button>
      </div>
    </template>

    <div
      v-if="showOfflineWindowNotice"
      role="status"
      class="flex items-start gap-3 rounded-xl border border-primary/20 bg-primary/5 px-4 py-3 text-sm"
      data-testid="history-offline-window"
      :data-truncated="historyWindow?.truncated ? 'true' : 'false'"
    >
      <MdiCloudOffOutline class="mt-0.5 size-4 shrink-0 text-primary" aria-hidden="true" />
      <div class="min-w-0 space-y-0.5">
        <p class="font-medium text-foreground">{{ $t("history.offline.window_title") }}</p>
        <p class="leading-relaxed text-muted-foreground">
          {{ $t("history.offline.window", { months: offlineWindowMonths }) }}
        </p>
      </div>
    </div>
  </section>
</template>
