<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import { Button } from "@/components/ui/button";
  import { Label } from "@/components/ui/label";
  import { Checkbox } from "@/components/ui/checkbox";
  import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
  import MdiLoading from "~icons/mdi/loading";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import { isCollectionBlocked } from "~/lib/collection-status";
  import { apiFailureMessage } from "~/lib/api/failure-message";
  import type { CurrenciesCurrency, Group } from "~~/lib/api/types/data-contracts";
  import { fmtCurrencyAsync } from "~/composables/utils";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t, locale } = useI18n();
  const preferences = useViewPreferences();

  useHead({ title: () => t("collection.tabs.settings") });

  const api = useUserApi();
  const confirm = useConfirm();
  const { isCloud } = useAppStatus();
  const { selectedCollection, load: reloadCollections } = useCollections();

  const loading = ref(true);
  const saving = ref(false);
  const lifecycleLoading = ref(false);
  const error = ref<string | null>(null);

  const group = ref<Group | null>(null);
  const currencies = ref<CurrenciesCurrency[]>([]);
  const name = ref("");
  const currencyCode = ref("USD");
  const currencyExample = ref("");
  const legacyLabelOriginsInput = ref("");
  const labelShowDescription = ref(false);
  const labelShowTags = ref(false);
  const labelShowLocation = ref(true);

  const applyLabelSettings = (settings?: Group["labelSettings"]) => {
    labelShowDescription.value = settings?.showDescription ?? false;
    labelShowTags.value = settings?.showTags ?? false;
    labelShowLocation.value = settings?.showLocation ?? true;
  };

  const ordinaryAccessBlocked = computed(() => isCollectionBlocked(selectedCollection.value));
  const closure = computed(() => group.value?.closure ?? selectedCollection.value?.closure ?? null);
  const closureState = computed(() => closure.value?.state ?? null);
  const isOwner = computed(() => selectedCollection.value?.role === "owner");
  const showLifecycle = computed(() => isCloud.value && isOwner.value);
  const canCloseCollection = computed(
    () => showLifecycle.value && (closureState.value === null || closureState.value === "cancelled")
  );
  const canManageOpenClosure = computed(() => showLifecycle.value && closureState.value === "open");
  const closureDeadline = computed(() =>
    closure.value?.deadlineAt ? fmtDate(closure.value.deadlineAt, "short", "date") : ""
  );
  const lifecycleBodyKey = computed(() => {
    if (closureState.value === "open") return "collection.lifecycle.open_body";
    if (closureState.value === "expired") return "collection.lifecycle.expired_body";
    return "collection.lifecycle.none_body";
  });

  const loadSettings = async () => {
    if (!selectedCollection.value) {
      loading.value = false;
      return;
    }

    loading.value = true;
    error.value = null;

    try {
      if (!currencies.value.length) {
        const respCurrencies = await api.group.currencies();
        if (respCurrencies.error) {
          toast.error(t("profile.toast.failed_get_currencies"));
        } else if (respCurrencies.data) {
          currencies.value = respCurrencies.data;
        }
      }

      const res = await api.group.get(selectedCollection.value.id);
      if (res.error || !res.data) {
        const msg = apiFailureMessage(t, res);
        error.value = msg;
        toast.error(msg);
        return;
      }

      group.value = res.data;
      name.value = res.data.name;
      currencyCode.value = res.data.currency;
      legacyLabelOriginsInput.value = (res.data.legacyLabelOrigins ?? []).join("\n");
      applyLabelSettings(res.data.labelSettings);
    } catch (e) {
      const msg = (e as Error).message ?? String(e);
      error.value = msg;
      toast.error(msg);
    } finally {
      loading.value = false;
    }
  };

  watch(
    () => selectedCollection.value?.id,
    () => {
      void loadSettings();
    },
    { immediate: true }
  );

  watch(
    [currencyCode, locale, () => preferences.value.overrideFormatLocale],
    async () => {
      if (!currencyCode.value) return;
      try {
        currencyExample.value = await fmtCurrencyAsync(1000, currencyCode.value, getLocaleCode());
      } catch {
        currencyExample.value = `${currencyCode.value} 1000`;
      }
    },
    { immediate: true }
  );

  const save = async () => {
    if (!selectedCollection.value) return;

    saving.value = true;
    error.value = null;

    try {
      const legacyLabelOrigins = legacyLabelOriginsInput.value
        .split(/[\n,]+/)
        .map(origin => origin.trim())
        .filter(Boolean);

      const res = await api.group.update(
        {
          name: name.value,
          currency: currencyCode.value,
          legacyLabelOrigins,
          labelSettings: {
            showDescription: labelShowDescription.value,
            showTags: labelShowTags.value,
            showLocation: labelShowLocation.value,
          },
        },
        selectedCollection.value.id
      );

      if (res.error || !res.data) {
        const msg = t("profile.toast.failed_update_group");
        error.value = msg;
        toast.error(msg);
        return;
      }

      group.value = res.data;
      legacyLabelOriginsInput.value = (res.data.legacyLabelOrigins ?? []).join("\n");
      applyLabelSettings(res.data.labelSettings);
      setCurrency(res.data.currency);
      toast.success(t("profile.toast.group_updated"));

      await reloadCollections();
    } catch (e) {
      const msg = (e as Error).message ?? String(e);
      error.value = msg;
      toast.error(msg);
    } finally {
      saving.value = false;
    }
  };

  const reloadAfterLifecycle = async () => {
    await reloadCollections();
    await loadSettings();
  };

  const runLifecycleAction = async (action: () => Promise<{ error?: unknown; data?: unknown }>, successKey: string) => {
    lifecycleLoading.value = true;
    try {
      const response = await action();
      if (response.error) {
        toast.error(apiFailureMessage(t, response));
        return;
      }
      toast.success(t(successKey));
      await reloadAfterLifecycle();
    } catch (e) {
      toast.error((e as Error).message ?? String(e));
    } finally {
      lifecycleLoading.value = false;
    }
  };

  const handleCloseCollection = async () => {
    if (!selectedCollection.value) return;
    const result = await confirm.open(t("collection.lifecycle.close_confirm"));
    if (result.isCanceled) return;
    await runLifecycleAction(() => api.group.close(selectedCollection.value?.id), "collection.lifecycle.closed");
  };

  const handleCancelClosure = async () => {
    if (!selectedCollection.value) return;
    const result = await confirm.open(t("collection.lifecycle.cancel_confirm"));
    if (result.isCanceled) return;
    await runLifecycleAction(
      () => api.group.cancelClosure(selectedCollection.value?.id),
      "collection.lifecycle.cancelled"
    );
  };

  const handleConfirmDeletion = async () => {
    if (!selectedCollection.value) return;
    const result = await confirm.open(t("collection.lifecycle.delete_now_confirm"));
    if (result.isCanceled) return;
    await runLifecycleAction(
      () => api.group.confirmDeletion(selectedCollection.value?.id),
      "collection.lifecycle.deletion_confirmed"
    );
  };
</script>

<template>
  <div class="space-y-4">
    <div v-if="loading" class="rounded-md border bg-card p-4 text-sm text-muted-foreground">
      {{ $t("global.loading") }}
    </div>

    <div v-else>
      <div v-if="!selectedCollection" class="rounded-md border bg-card p-4 text-sm text-muted-foreground">
        {{ $t("components.collection.selector.select_collection") }}
      </div>

      <div v-else class="space-y-4 rounded-md border bg-card p-4">
        <FormTextField v-model="name" :label="$t('global.title')" />

        <div>
          <Label for="currency"> {{ $t("profile.currency_format") }} </Label>
          <Select
            id="currency"
            :model-value="currencyCode"
            @update:model-value="val => (currencyCode = String(val || ''))"
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="c in currencies" :key="c.code" :value="c.code">
                {{ c.name }}
              </SelectItem>
            </SelectContent>
          </Select>
          <p class="m-2 text-sm">{{ $t("profile.example") }}: {{ currencyExample }}</p>
        </div>

        <div>
          <FormTextArea
            v-model="legacyLabelOriginsInput"
            :label="$t('collection.legacy_label_origins')"
            :placeholder="$t('collection.legacy_label_origins_placeholder')"
          />
          <p class="mt-1 px-1 text-sm text-muted-foreground">
            {{ $t("collection.legacy_label_origins_hint") }}
          </p>
        </div>

        <div class="space-y-3 border-t pt-4">
          <h2 class="text-base font-medium">
            {{ $t("collection.labels.title") }}
          </h2>
          <div class="flex items-start gap-3">
            <Checkbox id="label-show-description" v-model="labelShowDescription" class="mt-0.5" />
            <label for="label-show-description" class="cursor-pointer text-sm">
              <span class="font-medium">{{ $t("collection.labels.show_description") }}</span>
              <span class="block text-muted-foreground">{{ $t("collection.labels.show_description_hint") }}</span>
            </label>
          </div>
          <div class="flex items-start gap-3">
            <Checkbox id="label-show-tags" v-model="labelShowTags" class="mt-0.5" />
            <label for="label-show-tags" class="cursor-pointer text-sm">
              <span class="font-medium">{{ $t("collection.labels.show_tags") }}</span>
              <span class="block text-muted-foreground">{{ $t("collection.labels.show_tags_hint") }}</span>
            </label>
          </div>
          <div class="flex items-start gap-3">
            <Checkbox id="label-show-location" v-model="labelShowLocation" class="mt-0.5" />
            <label for="label-show-location" class="cursor-pointer text-sm">
              <span class="font-medium">{{ $t("collection.labels.show_location") }}</span>
              <span class="block text-muted-foreground">{{ $t("collection.labels.show_location_hint") }}</span>
            </label>
          </div>
        </div>

        <div v-if="!ordinaryAccessBlocked" class="mt-4">
          <Button variant="secondary" size="sm" :disabled="saving" @click="save">
            <MdiLoading v-if="saving" class="mr-2 inline-block animate-spin" />
            <span>{{ $t("profile.update_group") }}</span>
          </Button>
        </div>
      </div>

      <div v-if="showLifecycle" class="mt-4 space-y-3 rounded-md border bg-card p-4">
        <h2 class="text-lg font-medium">
          {{ $t("collection.lifecycle.title") }}
        </h2>
        <p class="text-sm text-muted-foreground">{{ $t(lifecycleBodyKey) }}</p>
        <p v-if="closureState === 'open' && closureDeadline" class="text-sm text-muted-foreground">
          {{ $t("collection.lifecycle.deadline", { date: closureDeadline }) }}
        </p>
        <div class="flex flex-wrap gap-2">
          <Button
            v-if="canCloseCollection"
            variant="destructive"
            size="sm"
            :disabled="lifecycleLoading"
            @click="handleCloseCollection"
          >
            <MdiLoading v-if="lifecycleLoading" class="mr-2 inline-block animate-spin" />
            <span>{{ $t("collection.lifecycle.close") }}</span>
          </Button>
          <template v-if="canManageOpenClosure">
            <Button variant="secondary" size="sm" :disabled="lifecycleLoading" @click="handleCancelClosure">
              <MdiLoading v-if="lifecycleLoading" class="mr-2 inline-block animate-spin" />
              <span>{{ $t("collection.lifecycle.cancel") }}</span>
            </Button>
            <Button variant="destructive" size="sm" :disabled="lifecycleLoading" @click="handleConfirmDeletion">
              <MdiLoading v-if="lifecycleLoading" class="mr-2 inline-block animate-spin" />
              <span>{{ $t("collection.lifecycle.delete_now") }}</span>
            </Button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
