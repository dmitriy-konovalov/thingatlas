<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import { Badge } from "@/components/ui/badge";
  import Currency from "~/components/global/Currency.vue";
  import DateTime from "~/components/global/DateTime.vue";
  import { validDate } from "~/composables/utils";
  import { HISTORY_DATE_FIELDS, HISTORY_PRICE_FIELDS } from "~/lib/entity-history";

  const props = defineProps<{
    fieldKey: string;
    value: unknown;
  }>();

  const { t, te } = useI18n();

  const ATTACHMENT_TYPE_KEYS: Record<string, string> = {
    photo: "items.photo",
    manual: "items.manual",
    warranty: "items.warranty",
    receipt: "items.receipt",
    attachment: "items.attachment",
  };

  function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
  }

  function recordText(record: Record<string, unknown> | null, key: string): string | null {
    const value = record?.[key];
    return typeof value === "string" && value.trim() !== "" ? value : null;
  }

  function recordAmount(record: Record<string, unknown> | null, key: string): string | number | null {
    const value = record?.[key];
    if (typeof value === "number" && Number.isFinite(value)) {
      return value;
    }
    if (typeof value === "string" && value.trim() !== "" && Number.isFinite(Number(value))) {
      return value;
    }
    return null;
  }

  const isEmpty = computed(() => {
    if (props.value === null || props.value === undefined) {
      return true;
    }
    return typeof props.value === "string" && props.value === "";
  });

  const isDateField = computed(() => HISTORY_DATE_FIELDS.has(props.fieldKey));
  const isPriceField = computed(() => HISTORY_PRICE_FIELDS.has(props.fieldKey));

  const dateValue = computed<string | undefined>(() => {
    if (!isDateField.value || typeof props.value !== "string" || !validDate(props.value)) {
      return undefined;
    }
    return props.value;
  });

  const priceValue = computed<string | number | null>(() => {
    if (!isPriceField.value) {
      return null;
    }
    if (typeof props.value === "number" && Number.isFinite(props.value)) {
      return props.value;
    }
    if (typeof props.value === "string" && props.value.trim() !== "" && Number.isFinite(Number(props.value))) {
      return props.value;
    }
    return null;
  });

  const tagNames = computed<string[] | null>(() => {
    if (props.fieldKey !== "tags" || !Array.isArray(props.value)) {
      return null;
    }
    return props.value
      .map(item => (isRecord(item) && typeof item.name === "string" ? item.name : null))
      .filter((name): name is string => name !== null);
  });

  const namedRefName = computed<string | null>(() => {
    if (isRecord(props.value) && typeof props.value.name === "string" && typeof props.value.id === "string") {
      return props.value.name;
    }
    return null;
  });

  const maintenance = computed<Record<string, unknown> | null>(() => {
    if (props.fieldKey.startsWith("maintenance:") && isRecord(props.value)) {
      return props.value;
    }
    return null;
  });
  const maintenanceName = computed(() => recordText(maintenance.value, "name"));
  const maintenanceDescription = computed(() => recordText(maintenance.value, "description"));
  const maintenanceCompleted = computed(() => {
    const value = recordText(maintenance.value, "completedDate");
    return value && validDate(value) ? value : null;
  });
  const maintenanceScheduled = computed(() => {
    const value = recordText(maintenance.value, "scheduledDate");
    return value && validDate(value) ? value : null;
  });
  const maintenanceCost = computed(() => recordAmount(maintenance.value, "cost"));
  const maintenanceHasContent = computed(
    () =>
      Boolean(maintenanceName.value) ||
      Boolean(maintenanceDescription.value) ||
      Boolean(maintenanceCompleted.value) ||
      Boolean(maintenanceScheduled.value) ||
      maintenanceCost.value !== null
  );

  const attachment = computed<Record<string, unknown> | null>(() => {
    if (props.fieldKey.startsWith("attachment:") && isRecord(props.value)) {
      return props.value;
    }
    return null;
  });
  const attachmentTitle = computed(() => recordText(attachment.value, "title") ?? recordText(attachment.value, "name"));
  const attachmentType = computed(() => recordText(attachment.value, "type"));
  const attachmentTypeLabel = computed(() => {
    const type = attachmentType.value;
    if (!type) {
      return null;
    }
    const key = ATTACHMENT_TYPE_KEYS[type];
    return key && te(key) ? t(key) : type;
  });
  const attachmentPrimary = computed(() => attachment.value?.primary === true);
  const attachmentExternal = computed(() => attachment.value?.externalLink === true);

  const arrayNames = computed<string[] | null>(() => {
    if (!Array.isArray(props.value) || props.value.length === 0) {
      return null;
    }
    const names = props.value.map(item => (isRecord(item) && typeof item.name === "string" ? item.name : null));
    return names.every((name): name is string => name !== null) ? names : null;
  });

  const jsonText = computed(() => JSON.stringify(props.value, null, 2) ?? String(props.value));

  type ValueKind =
    | "empty"
    | "date"
    | "price"
    | "boolean"
    | "number"
    | "tags"
    | "namedRef"
    | "maintenance"
    | "attachment"
    | "array"
    | "object"
    | "text";

  const kind = computed<ValueKind>(() => {
    if (isEmpty.value) {
      return "empty";
    }
    if (dateValue.value !== undefined) {
      return "date";
    }
    if (priceValue.value !== null) {
      return "price";
    }
    if (typeof props.value === "boolean") {
      return "boolean";
    }
    if (tagNames.value !== null) {
      return "tags";
    }
    if (namedRefName.value !== null) {
      return "namedRef";
    }
    if (maintenance.value !== null) {
      return "maintenance";
    }
    if (attachment.value !== null) {
      return "attachment";
    }
    if (typeof props.value === "number") {
      return "number";
    }
    if (typeof props.value === "string") {
      return "text";
    }
    if (Array.isArray(props.value)) {
      return "array";
    }
    if (isRecord(props.value)) {
      return "object";
    }
    return "text";
  });
</script>

<template>
  <span v-if="kind === 'empty'" class="text-muted-foreground">{{ $t("history.value.empty") }}</span>
  <DateTime v-else-if="kind === 'date'" :date="dateValue" format="human" datetime-type="date" />
  <Currency v-else-if="kind === 'price' && priceValue !== null" :amount="priceValue" />
  <span v-else-if="kind === 'boolean'">{{ value ? $t("global.yes") : $t("global.no") }}</span>
  <span v-else-if="kind === 'number'" class="tabular-nums">{{ value }}</span>
  <template v-else-if="kind === 'tags'">
    <span v-if="tagNames && tagNames.length === 0" class="text-muted-foreground">{{ $t("history.value.empty") }}</span>
    <div v-else class="flex flex-wrap gap-1">
      <Badge
        v-for="tag in tagNames ?? []"
        :key="tag"
        variant="outline"
        class="max-w-full whitespace-normal break-words font-normal"
      >
        {{ tag }}
      </Badge>
    </div>
  </template>
  <span v-else-if="kind === 'namedRef'" class="break-words">{{ namedRefName }}</span>
  <div v-else-if="kind === 'maintenance' && maintenanceHasContent" class="min-w-0 space-y-1">
    <div v-if="maintenanceName" class="break-words font-medium">{{ maintenanceName }}</div>
    <dl
      v-if="maintenanceCompleted || maintenanceScheduled || maintenanceCost !== null"
      class="grid gap-x-3 gap-y-0.5 text-xs sm:grid-cols-[auto_minmax(0,1fr)]"
    >
      <template v-if="maintenanceCompleted">
        <dt class="text-muted-foreground">{{ $t("maintenance.modal.completed_date") }}</dt>
        <dd class="min-w-0 break-words">
          <DateTime :date="maintenanceCompleted" format="human" datetime-type="date" />
        </dd>
      </template>
      <template v-if="maintenanceScheduled">
        <dt class="text-muted-foreground">{{ $t("maintenance.modal.scheduled_date") }}</dt>
        <dd class="min-w-0 break-words">
          <DateTime :date="maintenanceScheduled" format="human" datetime-type="date" />
        </dd>
      </template>
      <template v-if="maintenanceCost !== null">
        <dt class="text-muted-foreground">{{ $t("maintenance.modal.cost") }}</dt>
        <dd class="min-w-0 break-words"><Currency :amount="maintenanceCost" /></dd>
      </template>
    </dl>
    <p v-if="maintenanceDescription" class="whitespace-pre-wrap break-words text-xs text-muted-foreground">
      {{ maintenanceDescription }}
    </p>
  </div>
  <div v-else-if="kind === 'attachment'" class="min-w-0 space-y-1">
    <div class="break-words font-medium">{{ attachmentTitle ?? jsonText }}</div>
    <div
      v-if="attachmentTypeLabel || attachmentPrimary || attachmentExternal"
      class="flex flex-wrap items-center gap-1"
    >
      <Badge v-if="attachmentTypeLabel" variant="outline" class="font-normal">{{ attachmentTypeLabel }}</Badge>
      <Badge v-if="attachmentPrimary" variant="secondary" class="font-normal">
        {{ $t("history.attachment.primary") }}
      </Badge>
      <Badge v-if="attachmentExternal" variant="outline" class="font-normal">
        {{ $t("history.attachment.external_link") }}
      </Badge>
    </div>
  </div>
  <div v-else-if="kind === 'array' && arrayNames" class="flex flex-wrap gap-1">
    <Badge
      v-for="item in arrayNames"
      :key="item"
      variant="outline"
      class="max-w-full whitespace-normal break-words font-normal"
    >
      {{ item }}
    </Badge>
  </div>
  <code
    v-else-if="kind === 'array' || kind === 'object' || kind === 'maintenance'"
    class="block whitespace-pre-wrap break-all rounded bg-muted/60 px-2 py-1 text-xs"
  >
    {{ jsonText }}
  </code>
  <span v-else class="whitespace-pre-wrap break-words">{{ value }}</span>
</template>
