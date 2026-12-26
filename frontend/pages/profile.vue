<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import type { Detail } from "~~/components/global/DetailsSection/types";
  import MdiLoading from "~icons/mdi/loading";
  import MdiAccount from "~icons/mdi/account";
  import MdiDelete from "~icons/mdi/delete";
  import MdiFill from "~icons/mdi/fill";
  import MdiChartDonut from "~icons/mdi/chart-donut";
  import MdiKeyVariant from "~icons/mdi/key-variant";
  import MdiContentCopy from "~icons/mdi/content-copy";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import { Badge } from "@/components/ui/badge";
  import { Button } from "@/components/ui/button";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { useDialog } from "@/components/ui/dialog-provider";
  import LanguageSelector from "~/components/App/LanguageSelector.vue";
  import CorrespondingSourceOffer from "~/components/App/CorrespondingSourceOffer.vue";
  import AnalyticsSettingsLink from "~/components/App/AnalyticsSettingsLink.vue";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import ThemePicker from "~/components/App/ThemePicker.vue";
  import ItemDuplicateSettings from "~/components/Item/DuplicateSettings.vue";
  import FormPassword from "~/components/Form/Password.vue";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormCheckbox from "~/components/Form/Checkbox.vue";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import DetailsSection from "@/components/global/DetailsSection/DetailsSection.vue";
  import DateTime from "@/components/global/DateTime.vue";
  import PasswordScore from "~/components/global/PasswordScore.vue";
  import { PASSWORD_MIN_LENGTH, PASSWORD_RULES } from "~/lib/passwords";
  import type {
    APIKeyOut,
    AppKeyCreatePayload,
    AppKeyOut,
    CommercialUsageCounter,
  } from "~~/lib/api/types/data-contracts";
  import { useAppStatus } from "~/composables/use-app-status";
  import { apiFailureMessage } from "~/lib/api/failure-message";
  import { analyticsReturnToFromUrl, analyticsSettingsUrl, parseAnalyticsShellState } from "~/lib/analytics";

  const route = useRoute();
  const { t } = useI18n();
  const { status, isCloud } = useAppStatus();
  const productName = useProductName();

  // Hosted profiles are created without a local password, so changing it
  // through the core would always fail. The cabinet owns hosted credentials
  // and exposes its password screen at a deployment-configured address.
  const cabinetPasswordURL = computed(() => status.value?.cabinet?.passwordUrl ?? "");

  const analyticsSettingsHref = ref<string | null>(null);
  onMounted(() => {
    const landingUrl = parseAnalyticsShellState(window.__thingatlasAnalyticsConsent)?.landingUrl;
    if (!landingUrl) {
      return;
    }
    try {
      const returnTo = analyticsReturnToFromUrl(
        new URL(route.fullPath, window.location.origin),
        window.location.origin
      );
      analyticsSettingsHref.value = analyticsSettingsUrl(landingUrl, returnTo);
    } catch {
      analyticsSettingsHref.value = null;
    }
  });

  definePageMeta({
    middleware: ["auth"],
  });
  useHead({
    title: () => t("menu.profile"),
  });

  const api = useUserApi();
  const confirm = useConfirm();

  const { openDialog, closeDialog } = useDialog();

  const preferences = useViewPreferences();
  function setDisplayHeader() {
    preferences.value.displayLegacyHeader = !preferences.value.displayLegacyHeader;
  }
  function setLegacyImageFit() {
    preferences.value.legacyImageFit = !preferences.value.legacyImageFit;
  }

  const auth = useAuthContext();

  const details = computed(() => {
    return [
      {
        name: "global.name",
        text: auth.user?.name || t("global.unknown"),
      },
      {
        name: "global.email",
        text: auth.user?.email || t("global.unknown"),
      },
    ] as Detail[];
  });

  async function deleteProfile() {
    const result = await confirm.open(
      t(isCloud.value ? "profile.delete_account_hosted_confirm" : "profile.delete_account_confirm", {
        product: productName.value,
      })
    );

    if (result.isCanceled) {
      return;
    }

    const { response } = await api.user.delete();

    if (response?.status === 204) {
      toast.success(
        t(isCloud.value ? "profile.toast.hosted_profile_deleted" : "profile.toast.account_deleted", {
          product: productName.value,
        })
      );
      await useOfflineMode().signOut();
      auth.logout(api);
      navigateTo("/");
      return;
    }

    const message =
      isCloud.value && response?.status === 409
        ? "profile.toast.close_collections_before_delete"
        : "profile.toast.failed_delete_account";
    toast.error(t(message));
  }

  const passwordChange = reactive({
    loading: false,
    current: "",
    new: "",
    isValid: false,
  });

  async function changePassword() {
    passwordChange.loading = true;
    if (!passwordChange.isValid) {
      passwordChange.loading = false;
      return;
    }

    const { error } = await api.user.changePassword(passwordChange.current, passwordChange.new);

    if (error) {
      toast.error(t("profile.toast.failed_change_password"));
      passwordChange.loading = false;
      return;
    }

    toast.success(t("profile.toast.password_changed"));
    closeDialog(DialogID.ChangePassword);
    passwordChange.new = "";
    passwordChange.current = "";
    passwordChange.loading = false;
  }

  async function logoutAllDevices() {
    const outstanding = await useOfflineMode().getUnsubmittedCount();
    const baseMessage = t("profile.logout_all_confirm", { product: productName.value });
    const message =
      outstanding > 0 ? `${baseMessage}\n\n${t("offline.confirm.sign_out", { count: outstanding })}` : baseMessage;
    const result = await confirm.open(message);
    if (result.isCanceled) {
      return;
    }

    let serverError = false;
    let networkError = false;
    try {
      const { error } = await api.user.logoutAll();
      serverError = error;
    } catch {
      networkError = true;
    }

    // An explicit sign-out clears this principal's offline copies even when the
    // server cannot be reached, then ends the local session.
    await useOfflineMode().signOut();
    auth.invalidateSession();

    if (serverError || networkError) {
      toast.error(t("profile.toast.failed_logout_all"));
    } else {
      toast.success(t("profile.toast.logout_all_success"));
    }
    navigateTo("/");
  }

  // ---------------------------------------------------------------------------
  // Commercial usage (hosted SaaS only)

  const { usage, loading: usageLoading, failed: usageFailed, load: loadUsage } = useCommercialUsage(isCloud);

  type UsageRow = {
    id: string;
    label: string;
    used: string;
    limit: string | null;
    over: boolean;
  };

  function formatCount(value: number): string {
    return new Intl.NumberFormat(getLocaleCode()).format(value);
  }

  function formatBytes(bytes: number): string {
    const units = ["B", "KB", "MB", "GB", "TB"];
    let value = bytes;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
      value /= 1024;
      unit++;
    }
    const formatted = unit === 0 ? formatCount(value) : formatCount(Number(value.toFixed(1)));
    return `${formatted} ${units[unit]}`;
  }

  function formatExactBytes(bytes: number): string {
    return `${formatCount(bytes)} B`;
  }

  function usageRow(
    id: string,
    counter: CommercialUsageCounter,
    format: (value: number) => string,
    exactFormat: (value: number) => string = format
  ): UsageRow {
    const limit = counter.limit;
    const over = limit != null && counter.used > limit;
    // Rounding a readable unit can make an exceeded limit look equal (1,025 B
    // and 1,024 B both show as "1 KB"), so over-limit bytes stay exact.
    const formatValue = over ? exactFormat : format;
    return {
      id,
      label: `profile.usage.${id}`,
      used: formatValue(counter.used),
      limit: limit == null ? null : formatValue(limit),
      over,
    };
  }

  const usageRows = computed<UsageRow[]>(() => {
    const current = usage.value;
    if (!current) {
      return [];
    }
    return [
      usageRow("collection_places", current.collectionPlaces, formatCount),
      usageRow("items", current.items, formatCount),
      usageRow("attachment_bytes", current.attachmentBytes, formatBytes, formatExactBytes),
    ];
  });

  // ---------------------------------------------------------------------------
  // API keys

  const apiKeys = ref<APIKeyOut[]>([]);
  const apiKeysLoading = ref(false);

  async function loadApiKeys() {
    if (isCloud.value) {
      apiKeys.value = [];
      return;
    }

    apiKeysLoading.value = true;
    const { data, error } = await api.user.listApiKeys();
    apiKeysLoading.value = false;
    if (error) {
      toast.error(apiFailureMessage(t, { error, data }));
      return;
    }
    apiKeys.value = data ?? [];
  }

  const apiKeyForm = reactive({
    name: "",
    setExpiration: false,
    expiresAt: "",
    submitting: false,
  });

  function openCreateApiKey() {
    apiKeyForm.name = "";
    apiKeyForm.setExpiration = false;
    apiKeyForm.expiresAt = "";
    apiKeyForm.submitting = false;
    openDialog(DialogID.CreateApiKey);
  }

  const newApiKeyToken = ref<string | null>(null);

  // <input type="date"> gives YYYY-MM-DD; treat as end-of-day UTC so the key
  // remains valid through the chosen calendar day.
  function expirationDateToISO(date: string): string {
    return new Date(date + "T23:59:59Z").toISOString();
  }

  async function submitCreateApiKey() {
    if (!apiKeyForm.name.trim()) return;
    apiKeyForm.submitting = true;

    let expiresAt: string | null = null;
    if (apiKeyForm.setExpiration && apiKeyForm.expiresAt) {
      expiresAt = expirationDateToISO(apiKeyForm.expiresAt);
    }

    const { data, error } = await api.user.createApiKey({
      name: apiKeyForm.name.trim(),
      expiresAt,
    });

    apiKeyForm.submitting = false;

    if (error || !data) {
      toast.error(t("profile.toast.failed_api_key_create"));
      return;
    }

    closeDialog(DialogID.CreateApiKey);
    newApiKeyToken.value = data.token;
    openDialog(DialogID.CreateApiKeyResult);
    toast.success(t("profile.toast.api_key_created"));
    await loadApiKeys();
  }

  async function copyApiKey() {
    if (!newApiKeyToken.value) return;
    try {
      await navigator.clipboard.writeText(newApiKeyToken.value);
      toast.success(t("profile.api_key_copied"));
    } catch {
      // Clipboard API can be blocked by the browser; surface no error toast,
      // the user can still copy manually from the visible field.
    }
  }

  function dismissApiKeyResult() {
    closeDialog(DialogID.CreateApiKeyResult);
    newApiKeyToken.value = null;
  }

  async function revokeApiKey(key: APIKeyOut) {
    const result = await confirm.open(t("profile.api_key_delete_confirm"));
    if (result.isCanceled) return;

    const { error } = await api.user.deleteApiKey(key.id);
    if (error) {
      toast.error(t("profile.toast.failed_api_key_delete"));
      return;
    }
    toast.success(t("profile.toast.api_key_deleted"));
    await loadApiKeys();
  }

  // ---------------------------------------------------------------------------
  // Hosted App keys (SaaS only)

  type AppKeyCollectionOption = { id: string; name: string };
  type AppKeyFormCollection = AppKeyCollectionOption & {
    selected: boolean;
    access: "read" | "write";
  };

  const appKeys = ref<AppKeyOut[]>([]);
  const appKeysLoading = ref(false);
  const appKeyCollections = ref<AppKeyCollectionOption[]>([]);

  async function loadAppKeys() {
    if (!isCloud.value) {
      appKeys.value = [];
      return;
    }
    appKeysLoading.value = true;
    const { data, error } = await api.user.listAppKeys();
    appKeysLoading.value = false;
    if (error) {
      toast.error(apiFailureMessage(t, { error, data }));
      return;
    }
    appKeys.value = data ?? [];
  }

  async function loadAppKeyCollections() {
    if (!isCloud.value) {
      appKeyCollections.value = [];
      return;
    }
    const { data, error } = await api.group.getAll();
    if (error || !Array.isArray(data)) {
      return;
    }
    appKeyCollections.value = data.map(group => ({ id: group.id, name: group.name }));
  }

  const appKeyForm = reactive({
    name: "",
    noExpiration: false,
    setExpiration: false,
    expiresAt: "",
    submitting: false,
    collections: [] as AppKeyFormCollection[],
  });

  watch(
    () => appKeyForm.noExpiration,
    value => {
      if (value) appKeyForm.setExpiration = false;
    }
  );
  watch(
    () => appKeyForm.setExpiration,
    value => {
      if (value) appKeyForm.noExpiration = false;
    }
  );

  const canSubmitAppKey = computed(() => {
    if (!appKeyForm.name.trim()) return false;
    if (appKeyForm.setExpiration && !appKeyForm.expiresAt) return false;
    return appKeyForm.collections.some(collection => collection.selected);
  });

  async function openCreateAppKey() {
    appKeyForm.name = "";
    appKeyForm.noExpiration = false;
    appKeyForm.setExpiration = false;
    appKeyForm.expiresAt = "";
    appKeyForm.submitting = false;
    appKeyForm.collections = [];
    openDialog(DialogID.CreateAppKey);
    await loadAppKeyCollections();
    appKeyForm.collections = appKeyCollections.value.map(collection => ({
      ...collection,
      selected: false,
      access: "read",
    }));
  }

  async function submitCreateAppKey() {
    if (!canSubmitAppKey.value) return;
    appKeyForm.submitting = true;

    const payload: AppKeyCreatePayload = {
      name: appKeyForm.name.trim(),
      noExpiration: appKeyForm.noExpiration,
      collections: appKeyForm.collections
        .filter(collection => collection.selected)
        .map(collection => ({
          collectionId: collection.id,
          access: collection.access,
        })),
    };
    if (appKeyForm.setExpiration && appKeyForm.expiresAt) {
      payload.expiresAt = expirationDateToISO(appKeyForm.expiresAt);
    }

    const { data, error } = await api.user.createAppKey(payload);
    appKeyForm.submitting = false;

    if (error || !data) {
      toast.error(t("profile.toast.failed_app_key_create"));
      return;
    }

    closeDialog(DialogID.CreateAppKey);
    newApiKeyToken.value = data.token;
    openDialog(DialogID.CreateApiKeyResult);
    toast.success(t("profile.toast.app_key_created"));
    await loadAppKeys();
  }

  async function revokeAppKey(key: AppKeyOut) {
    const result = await confirm.open(t("profile.app_key_delete_confirm"));
    if (result.isCanceled) return;

    const { error } = await api.user.deleteAppKey(key.id);
    if (error) {
      toast.error(t("profile.toast.failed_app_key_delete"));
      return;
    }
    toast.success(t("profile.toast.app_key_deleted"));
    await loadAppKeys();
  }

  function appKeyCollectionName(collectionId: string): string {
    return appKeyCollections.value.find(collection => collection.id === collectionId)?.name ?? collectionId;
  }

  watch(
    status,
    current => {
      if (current?.cloud) {
        apiKeys.value = [];
        void loadAppKeys();
        void loadAppKeyCollections();
      } else if (current) {
        appKeys.value = [];
        void loadApiKeys();
      }
    },
    { immediate: true }
  );
</script>

<template>
  <div>
    <Dialog :dialog-id="DialogID.DuplicateSettings">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("items.duplicate.title") }}</DialogTitle>
        </DialogHeader>
        <ItemDuplicateSettings v-model="preferences.duplicateSettings" />
        <p class="text-sm text-muted-foreground">
          {{ $t("items.duplicate.override_instructions") }}
        </p>
      </DialogContent>
    </Dialog>

    <Dialog :dialog-id="DialogID.CreateApiKey">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("profile.api_key_create") }}</DialogTitle>
        </DialogHeader>

        <form @submit.prevent="submitCreateApiKey">
          <FormTextField
            v-model="apiKeyForm.name"
            :label="$t('profile.api_key_name')"
            :placeholder="$t('profile.api_key_name_placeholder')"
            :required="true"
            class="mb-2"
          />
          <div class="mb-2 max-w-[260px]">
            <FormCheckbox v-model="apiKeyForm.setExpiration" :label="$t('profile.api_key_set_expiration')" />
          </div>
          <p v-if="!apiKeyForm.setExpiration" class="mb-2 text-sm text-muted-foreground">
            {{ $t("profile.api_key_default_expiration") }}
          </p>
          <div v-if="apiKeyForm.setExpiration" class="mb-2">
            <label class="mb-1 block text-sm font-medium">{{ $t("profile.api_key_expires_at") }}</label>
            <input
              v-model="apiKeyForm.expiresAt"
              type="date"
              class="w-full rounded-md border bg-background px-3 py-2 text-sm"
              :required="apiKeyForm.setExpiration"
            />
          </div>

          <DialogFooter>
            <Button :disabled="apiKeyForm.submitting || !apiKeyForm.name.trim()" type="submit">
              <MdiLoading v-if="apiKeyForm.submitting" class="animate-spin" />
              {{ $t("global.create") }}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog :dialog-id="DialogID.CreateAppKey">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("profile.app_key_create") }}</DialogTitle>
        </DialogHeader>

        <form @submit.prevent="submitCreateAppKey">
          <FormTextField
            v-model="appKeyForm.name"
            :label="$t('profile.app_key_name')"
            :placeholder="$t('profile.app_key_name_placeholder')"
            :required="true"
            class="mb-2"
          />
          <div class="mb-2 space-y-1">
            <FormCheckbox v-model="appKeyForm.noExpiration" :label="$t('profile.app_key_no_expiration')" />
            <FormCheckbox v-model="appKeyForm.setExpiration" :label="$t('profile.app_key_set_expiration')" />
          </div>
          <p v-if="!appKeyForm.noExpiration && !appKeyForm.setExpiration" class="mb-2 text-sm text-muted-foreground">
            {{ $t("profile.api_key_default_expiration") }}
          </p>
          <div v-if="appKeyForm.setExpiration" class="mb-2">
            <label class="mb-1 block text-sm font-medium">{{ $t("profile.app_key_expires_at") }}</label>
            <input
              v-model="appKeyForm.expiresAt"
              type="date"
              class="w-full rounded-md border bg-background px-3 py-2 text-sm"
              :required="appKeyForm.setExpiration"
            />
          </div>

          <div class="mb-3">
            <p class="mb-1 text-sm font-medium">{{ $t("profile.app_key_collections") }}</p>
            <p class="mb-2 text-sm text-muted-foreground">{{ $t("profile.app_key_collections_hint") }}</p>
            <div v-if="appKeyForm.collections.length" class="space-y-2">
              <div
                v-for="collection in appKeyForm.collections"
                :key="collection.id"
                class="flex flex-wrap items-center gap-2 rounded-md border p-2"
              >
                <FormCheckbox v-model="collection.selected" :label="collection.name" class="mr-auto" />
                <select
                  v-model="collection.access"
                  class="rounded-md border bg-background px-2 py-1 text-sm"
                  :disabled="!collection.selected"
                  :aria-label="$t('profile.app_key_access')"
                >
                  <option value="read">{{ $t("profile.app_key_access_read") }}</option>
                  <option value="write">{{ $t("profile.app_key_access_write") }}</option>
                </select>
              </div>
            </div>
            <p v-else class="text-sm text-muted-foreground">{{ $t("profile.app_key_no_collections") }}</p>
          </div>

          <DialogFooter>
            <Button :disabled="appKeyForm.submitting || !canSubmitAppKey" type="submit">
              <MdiLoading v-if="appKeyForm.submitting" class="animate-spin" />
              {{ $t("global.create") }}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog :dialog-id="DialogID.CreateApiKeyResult">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("profile.api_key_token_label") }}</DialogTitle>
        </DialogHeader>

        <p class="text-sm text-muted-foreground">
          {{ $t("profile.api_key_token_warning") }}
        </p>

        <div class="flex items-center gap-2">
          <input
            :value="newApiKeyToken ?? ''"
            readonly
            class="w-full rounded-md border bg-muted px-3 py-2 font-mono text-sm"
            @focus="($event.target as HTMLInputElement).select()"
          />
          <Button variant="secondary" size="icon" :aria-label="$t('profile.api_key_copy')" @click="copyApiKey">
            <MdiContentCopy />
          </Button>
        </div>

        <DialogFooter>
          <Button @click="dismissApiKeyResult">{{ $t("global.close") }}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog :dialog-id="DialogID.ChangePassword">
      <DialogContent>
        <DialogHeader>
          <DialogTitle> {{ $t("profile.change_password") }} </DialogTitle>
        </DialogHeader>

        <form id="change-password-form" name="change-password" method="post" @submit.prevent="changePassword">
          <FormPassword
            id="current-password"
            v-model="passwordChange.current"
            :label="$t('profile.current_password')"
            name="current-password"
            autocomplete="current-password"
            placeholder=""
            :required="true"
            class="mb-2"
          />
          <FormPassword
            id="new-password"
            v-model="passwordChange.new"
            :label="$t('profile.new_password')"
            name="new-password"
            autocomplete="new-password"
            placeholder=""
            :min-length="PASSWORD_MIN_LENGTH"
            :passwordrules="PASSWORD_RULES"
            :required="true"
          />
          <PasswordScore v-model:valid="passwordChange.isValid" :password="passwordChange.new" />

          <DialogFooter>
            <Button :disabled="!passwordChange.isValid || passwordChange.loading" type="submit">
              <MdiLoading v-if="passwordChange.loading" class="animate-spin" />
              {{ $t("global.submit") }}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <BaseContainer class="flex flex-col gap-4">
      <BaseCard>
        <template #title>
          <BaseSectionHeader>
            <MdiAccount class="-mt-1 mr-2" />
            <span> {{ $t("profile.user_profile") }} </span>
            <template #description> {{ $t("profile.user_profile_sub") }} </template>
          </BaseSectionHeader>
        </template>

        <DetailsSection :details="details" />

        <div class="p-4">
          <div class="flex flex-wrap gap-2" data-testid="profile-actions">
            <Button v-if="isCloud" as-child variant="secondary" size="sm">
              <a data-testid="cabinet-password-link" :href="cabinetPasswordURL">
                {{ $t("profile.change_password") }}
              </a>
            </Button>
            <Button
              v-else-if="!isCloud"
              variant="secondary"
              size="sm"
              data-testid="local-password-change"
              @click="openDialog(DialogID.ChangePassword)"
            >
              {{ $t("profile.change_password") }}
            </Button>
            <Button variant="secondary" size="sm" data-testid="profile-logout-all" @click="logoutAllDevices">
              {{ $t("profile.logout_all_devices") }}
            </Button>
            <Button
              variant="secondary"
              size="sm"
              data-testid="profile-duplicate-settings"
              @click="openDialog(DialogID.DuplicateSettings)"
            >
              {{ $t("items.duplicate.title") }}
            </Button>
            <AnalyticsSettingsLink v-if="analyticsSettingsHref" :href="analyticsSettingsHref" />
          </div>
        </div>
        <LanguageSelector />
      </BaseCard>

      <BaseCard data-testid="profile-offline-copies">
        <template #title>
          <BaseSectionHeader>
            <MdiCloudDownloadOutline class="-mt-1 mr-2" />
            <span>{{ $t("offline.settings.nav") }}</span>
          </BaseSectionHeader>
        </template>
        <div class="p-4">
          <div
            class="offline-shell offline-tile flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between"
          >
            <div class="flex min-w-0 items-start gap-3">
              <span
                class="grid size-10 shrink-0 place-items-center rounded-xl bg-[color:var(--offline-selection)] text-[color:var(--offline-text)]"
              >
                <MdiCloudDownloadOutline class="size-5" aria-hidden="true" />
              </span>
              <p class="max-w-md text-sm leading-relaxed text-[color:var(--offline-muted)]">
                {{ $t("offline.settings.profile_summary") }}
              </p>
            </div>
            <Button as-child class="h-10 shrink-0" data-testid="profile-offline-settings-link">
              <NuxtLink to="/offline">{{ $t("offline.settings.open_settings") }}</NuxtLink>
            </Button>
          </div>
        </div>
      </BaseCard>

      <BaseCard v-if="isCloud">
        <template #title>
          <BaseSectionHeader>
            <MdiChartDonut class="-mt-1 mr-2" />
            <span>{{ $t("profile.usage.title") }}</span>
            <template #description>{{ $t("profile.usage.sub") }}</template>
          </BaseSectionHeader>
        </template>

        <div class="px-4 pb-4">
          <div v-if="usageLoading" class="flex items-center gap-2 p-2 text-sm text-muted-foreground">
            <MdiLoading class="animate-spin" />
            {{ $t("profile.usage.loading") }}
          </div>

          <div v-else-if="usageFailed" class="flex flex-wrap items-center gap-2 rounded-md border p-3 text-sm">
            <p class="mr-auto">{{ $t("profile.usage.error") }}</p>
            <Button variant="secondary" size="sm" @click="loadUsage">
              {{ $t("profile.usage.retry") }}
            </Button>
          </div>

          <template v-else-if="usage">
            <p v-if="!usage.limitsActive" class="mb-3 text-sm text-muted-foreground">
              {{ $t("profile.usage.no_limits") }}
            </p>
            <div class="mx-1 divide-y rounded-md border">
              <div v-for="row in usageRows" :key="row.id" class="flex flex-wrap items-center gap-x-3 gap-y-1 p-3">
                <div class="min-w-0">
                  <p class="font-medium">{{ $t(row.label) }}</p>
                  <p class="text-sm text-muted-foreground">
                    <template v-if="row.limit !== null">
                      {{
                        $t("profile.usage.used_of_limit", {
                          used: row.used,
                          limit: row.limit,
                        })
                      }}
                    </template>
                    <template v-else>{{ row.used }}</template>
                  </p>
                </div>
                <Badge v-if="row.over" variant="destructive" class="ml-auto">
                  {{ $t("profile.usage.over_limit") }}
                </Badge>
              </div>
            </div>
          </template>
        </div>
      </BaseCard>

      <BaseCard v-if="isCloud">
        <template #title>
          <BaseSectionHeader>
            <MdiKeyVariant class="-mt-1 mr-2" />
            <span>{{ $t("profile.app_keys") }}</span>
            <template #description>{{ $t("profile.app_keys_sub") }}</template>
          </BaseSectionHeader>
        </template>

        <div class="px-4 pb-4">
          <div class="mx-1 divide-y rounded-md border">
            <p v-if="!appKeysLoading && appKeys.length === 0" class="p-2 text-center text-sm">
              {{ $t("profile.no_app_keys") }}
            </p>
            <article v-for="k in appKeys" :key="k.id" class="p-2" :data-testid="`app-key-${k.id}`">
              <div class="flex flex-wrap items-center gap-2">
                <p class="mr-auto text-lg">{{ k.name }}</p>
                <Button
                  variant="destructive"
                  size="icon"
                  :aria-label="$t('global.delete')"
                  :data-testid="`revoke-app-key-${k.id}`"
                  @click="revokeAppKey(k)"
                >
                  <MdiDelete />
                </Button>
              </div>
              <div class="flex flex-wrap justify-between gap-x-4 gap-y-1 py-1 text-sm text-muted-foreground">
                <p>
                  {{ $t("profile.api_key_created") }}:
                  <DateTime format="relative" datetime-type="time" :date="k.createdAt" />
                </p>
                <p>
                  {{ $t("profile.api_key_last_used") }}:
                  <template v-if="k.lastUsedAt">
                    <DateTime format="relative" datetime-type="time" :date="k.lastUsedAt" />
                  </template>
                  <template v-else>{{ $t("profile.api_key_never_used") }}</template>
                </p>
                <p>
                  {{ $t("profile.api_key_expires_at") }}:
                  <template v-if="k.expiresAt">
                    <DateTime format="human" datetime-type="date" :date="k.expiresAt" />
                  </template>
                  <template v-else>{{ $t("profile.api_key_no_expiration") }}</template>
                </p>
              </div>
              <div class="flex flex-wrap gap-1 py-1">
                <Badge
                  v-for="c in k.collections"
                  :key="c.collectionId"
                  variant="secondary"
                  :data-collection-id="c.collectionId"
                >
                  {{ appKeyCollectionName(c.collectionId) }} · {{ $t(`profile.app_key_access_${c.access}`) }}
                </Badge>
              </div>
            </article>
          </div>

          <div class="mt-4">
            <Button variant="secondary" size="sm" data-testid="create-app-key" @click="openCreateAppKey">
              {{ $t("profile.app_key_create") }}
            </Button>
          </div>
        </div>
      </BaseCard>

      <BaseCard v-if="!isCloud">
        <template #title>
          <BaseSectionHeader>
            <MdiKeyVariant class="-mt-1 mr-2" />
            <span>{{ $t("profile.api_keys") }}</span>
            <template #description>{{ $t("profile.api_keys_sub") }}</template>
          </BaseSectionHeader>
        </template>

        <div class="px-4 pb-4">
          <div class="mx-1 divide-y rounded-md border">
            <p v-if="!apiKeysLoading && apiKeys.length === 0" class="p-2 text-center text-sm">
              {{ $t("profile.no_api_keys") }}
            </p>
            <article v-for="k in apiKeys" :key="k.id" class="p-2">
              <div class="flex flex-wrap items-center gap-2">
                <p class="mr-auto text-lg">{{ k.name }}</p>
                <Button variant="destructive" size="icon" :aria-label="$t('global.delete')" @click="revokeApiKey(k)">
                  <MdiDelete />
                </Button>
              </div>
              <div class="flex flex-wrap justify-between gap-x-4 gap-y-1 py-1 text-sm text-muted-foreground">
                <p>
                  {{ $t("profile.api_key_created") }}:
                  <DateTime format="relative" datetime-type="time" :date="k.createdAt" />
                </p>
                <p>
                  {{ $t("profile.api_key_last_used") }}:
                  <template v-if="k.lastUsedAt">
                    <DateTime format="relative" datetime-type="time" :date="k.lastUsedAt" />
                  </template>
                  <template v-else>{{ $t("profile.api_key_never_used") }}</template>
                </p>
                <p>
                  {{ $t("profile.api_key_expires_at") }}:
                  <template v-if="k.expiresAt">
                    <DateTime format="human" datetime-type="date" :date="k.expiresAt" />
                  </template>
                  <template v-else>{{ $t("profile.api_key_no_expiration") }}</template>
                </p>
              </div>
            </article>
          </div>

          <div class="mt-4">
            <Button variant="secondary" size="sm" @click="openCreateApiKey">
              {{ $t("profile.api_key_create") }}
            </Button>
          </div>
        </div>
      </BaseCard>

      <!-- TODO: Remove this notice once users are familiar with the collection-based settings. -->
      <BaseCard v-if="!isCloud">
        <template #title>
          <BaseSectionHeader>
            <span> {{ $t("profile.moved_notice_title") }} </span>
            <template #description>
              {{ $t("profile.moved_notice_description") }}
            </template>
          </BaseSectionHeader>
        </template>

        <div class="space-y-2 px-4 pb-4 text-sm text-muted-foreground">
          <p v-if="!isCloud">
            {{ $t("profile.moved_notice_body") }}
          </p>
          <div class="flex flex-wrap gap-2">
            <NuxtLink to="/collection/settings" class="text-primary underline">
              {{ $t("profile.moved_notice_link_settings") }}
            </NuxtLink>
            <NuxtLink v-if="!isCloud" to="/collection/notifiers" class="text-primary underline">
              {{ $t("profile.moved_notice_link_notifiers") }}
            </NuxtLink>
            <NuxtLink to="/collection/invites" class="text-primary underline">
              {{ $t("profile.moved_notice_link_invites") }}
            </NuxtLink>
          </div>
        </div>
      </BaseCard>
      <BaseCard>
        <template #title>
          <BaseSectionHeader>
            <MdiFill class="mr-2" />
            <span> {{ $t("profile.theme_settings") }} </span>
            <template #description>
              {{ $t("profile.theme_settings_sub") }}
            </template>
          </BaseSectionHeader>
        </template>

        <div class="px-4 pb-4">
          <div class="mb-3 flex gap-2">
            <Button variant="secondary" size="sm" @click="setDisplayHeader">
              {{
                $t("profile.display_legacy_header", {
                  currentValue: preferences.displayLegacyHeader,
                })
              }}
            </Button>
            <Button variant="secondary" size="sm" @click="setLegacyImageFit">
              {{
                $t("profile.legacy_image_fit", {
                  currentValue: preferences.legacyImageFit,
                })
              }}
            </Button>
          </div>
          <ThemePicker />
        </div>
      </BaseCard>

      <BaseCard>
        <template #title>
          <BaseSectionHeader>
            <MdiDelete class="-mt-1 mr-2" />
            <span>
              {{ $t(isCloud ? "profile.delete_hosted_profile" : "profile.delete_account", { product: productName }) }}
            </span>
            <template #description>
              {{ $t(isCloud ? "profile.delete_account_hosted_sub" : "profile.delete_account_sub") }}
            </template>
          </BaseSectionHeader>
        </template>
        <div class="border-t-2 p-4 px-6">
          <Button size="sm" variant="destructive" data-testid="delete-profile" @click="deleteProfile">
            {{ $t(isCloud ? "profile.delete_hosted_profile" : "profile.delete_account", { product: productName }) }}
          </Button>
        </div>
      </BaseCard>

      <!-- Hosted builds publish their exact Corresponding Source here so every
      signed-in user can reach it through ordinary navigation, even without a
      collection or an active subscription. It is the last block of the profile
      page, after the destructive account action; self-host renders nothing. -->
      <CorrespondingSourceOffer />
    </BaseContainer>
  </div>
</template>

<style scoped></style>
