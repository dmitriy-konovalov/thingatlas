<template>
  <section
    v-if="visible"
    class="mb-4 rounded-lg border bg-card p-3 shadow-sm"
    role="status"
    aria-live="polite"
    data-testid="batch-result-summary"
  >
    <div class="flex flex-wrap items-center gap-2">
      <span class="text-sm font-semibold">{{ $t("offline.batch.title") }}</span>
      <span class="text-sm" data-testid="batch-result-total">
        {{ $t("offline.batch.total", { count: summary.total }) }}
      </span>
      <span class="text-sm text-emerald-700 dark:text-emerald-300" data-testid="batch-result-applied">
        {{ $t("offline.batch.applied", { count: summary.applied }) }}
      </span>
      <span
        v-if="summary.attention > 0"
        class="text-sm font-medium text-destructive"
        data-testid="batch-result-attention"
      >
        {{ $t("offline.batch.attention", { count: summary.attention }) }}
      </span>
      <span
        v-if="summary.waiting > 0"
        class="text-sm text-amber-800 dark:text-amber-300"
        data-testid="batch-result-waiting"
      >
        {{ $t("offline.batch.waiting", { count: summary.waiting }) }}
      </span>
      <Button class="ml-auto" size="sm" variant="ghost" data-testid="batch-result-dismiss" @click="dismiss()">
        {{ $t("offline.batch.dismiss") }}
      </Button>
    </div>
    <ul class="mt-2 flex flex-col divide-y rounded-md border">
      <li
        v-for="entry in summary.entries"
        :key="entry.commandId"
        class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm"
        data-testid="batch-result-row"
        :data-status="entry.status"
        :data-record-id="entry.recordId"
        :data-command-id="entry.commandId"
      >
        <span class="min-w-0 flex-1 truncate font-medium">{{ entry.name }}</span>
        <span class="text-xs text-muted-foreground">{{ entry.recordId }}</span>
        <span
          class="rounded-full border px-2 py-0.5 text-xs"
          :class="
            entry.status === 'accepted'
              ? 'border-emerald-500/40 text-emerald-700 dark:text-emerald-300'
              : entry.status === 'conflict' || entry.status === 'requires_review'
                ? 'border-destructive/40 text-destructive'
                : 'border-amber-500/40 text-amber-800 dark:text-amber-300'
          "
        >
          {{ $t(entry.statusLabelKey) }}
        </span>
        <span v-if="entry.reason" class="basis-full text-xs text-destructive">
          {{ entry.reasonLabelKey ? $t(entry.reasonLabelKey) : entry.reason }}
        </span>
      </li>
    </ul>
    <div v-if="summary.attention > 0 && active" class="mt-2 flex justify-end">
      <Button size="sm" variant="outline" as-child data-testid="batch-result-review-link">
        <NuxtLink :to="`/offline/review?collection=${active.collectionId}`">
          {{ $t("offline.batch.open_review") }}
        </NuxtLink>
      </Button>
    </div>
  </section>
</template>

<script setup lang="ts">
  import { Button } from "@/components/ui/button";
  import { useEntityBatchResults } from "~/composables/use-entity-batch-results";

  const { active, summary, visible, dismiss } = useEntityBatchResults();
</script>
