<script setup lang="ts">
  import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { useRoute } from "#imports";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import MdiBookOpenPageVariantOutline from "~icons/mdi/book-open-page-variant-outline";
  import MdiCellphoneLock from "~icons/mdi/cellphone-lock";
  import MdiPencilOffOutline from "~icons/mdi/pencil-off-outline";
  import MdiLoading from "~icons/mdi/loading";
  import MdiCheckCircleOutline from "~icons/mdi/check-circle-outline";
  import { Button } from "@/components/ui/button";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useCollections } from "~/composables/use-collections";
  import { offlineInstanceId } from "~/lib/offline/session-cache";
  import {
    dismissOfflineOnboardingForever,
    isOfflineOnboardingPermanentlyDismissed,
    isOfflineOnboardingSnoozedForSession,
    isStandalonePwa,
    offlineOnboardingKeys,
    shouldShowOfflineOnboarding,
    snoozeOfflineOnboardingForSession,
  } from "~/lib/offline/onboarding";

  const { t } = useI18n();
  const route = useRoute();
  const offline = useOfflineMode();
  const { collections, selectedCollection, load: loadCollections } = useCollections();
  const authCtx = useAuthContext();
  const isOnline = useOnline();

  const preview = computed(() => route.query["offline-onboarding"] === "preview");
  const previewClosed = ref(false);
  const closed = ref(false);
  const standalone = ref(false);
  const savedIds = ref<string[]>([]);
  const savedChecked = ref(false);
  const permanentlyDismissed = ref(false);
  const snoozedForSession = ref(false);

  const mode = ref<"idle" | "saving" | "saved" | "error">("idle");
  const errorMessage = ref("");
  const progress = ref(0);
  const committedFiles = ref(0);
  const requiredFiles = ref(0);
  const filesSyncing = ref(false);
  const filesReady = ref(false);
  const primaryButton = ref<InstanceType<typeof Button> | null>(null);

  let unsubscribe: (() => void) | null = null;
  let savingCollectionId: string | null = null;

  const principalId = computed(() => authCtx.user?.id ?? "");
  const keys = computed(() =>
    principalId.value ? offlineOnboardingKeys(offlineInstanceId(), principalId.value) : null
  );
  const targetCollection = computed(() => selectedCollection.value ?? collections.value[0] ?? null);
  const hasSavedCopy = computed(
    () => savedIds.value.length > 0 || Boolean(offline.saved.value && offline.state.value?.saved)
  );

  const eligible = computed(() =>
    shouldShowOfflineOnboarding({
      isStandalone: standalone.value,
      isOnline: isOnline.value,
      hasSavedCopy: hasSavedCopy.value,
      hasCollections: collections.value.length > 0,
      permanentlyDismissed: permanentlyDismissed.value,
      snoozedForSession: snoozedForSession.value,
      preview: false,
    })
  );

  const visible = computed(() => {
    if (preview.value) {
      return !previewClosed.value && collections.value.length > 0;
    }
    if (closed.value) return false;
    if (mode.value === "saving" || mode.value === "saved") return true;
    if (route.path === "/offline") return false;
    return eligible.value && savedChecked.value;
  });

  function refreshDismissalFlags(): void {
    if (!keys.value) {
      permanentlyDismissed.value = false;
      snoozedForSession.value = false;
      return;
    }
    permanentlyDismissed.value = isOfflineOnboardingPermanentlyDismissed(keys.value.permanent);
    snoozedForSession.value = isOfflineOnboardingSnoozedForSession(keys.value.session);
  }

  async function refreshSavedCollections(): Promise<void> {
    const client = offline.getClient();
    if (!client) {
      savedIds.value = [];
      savedChecked.value = false;
      return;
    }
    try {
      savedIds.value = await client.listSavedCollectionIds();
    } catch {
      savedIds.value = [];
    } finally {
      savedChecked.value = true;
    }
  }

  async function refreshProgress(collectionId = savingCollectionId): Promise<void> {
    const client = offline.getClient();
    if (!client || !collectionId) return;
    const state = await client.getState(collectionId).catch(() => null);
    if (!state) return;
    requiredFiles.value = state.requiredFileCount;
    committedFiles.value = state.committedFileCount;
    filesSyncing.value = state.filesSyncing;
    filesReady.value = state.filesReady;
    if (state.requiredBytes > 0) {
      progress.value = Math.min(100, Math.round((state.downloadedBytes / state.requiredBytes) * 100));
    } else if (state.requiredFileCount > 0) {
      progress.value = Math.min(100, Math.round((state.committedFileCount / state.requiredFileCount) * 100));
    } else {
      progress.value = state.dataReady ? 100 : 0;
    }
  }

  function stopSubscription(): void {
    unsubscribe?.();
    unsubscribe = null;
  }

  function closeAndSnooze(): void {
    if (preview.value) {
      previewClosed.value = true;
      return;
    }
    if (keys.value) {
      snoozeOfflineOnboardingForSession(keys.value.session);
    }
    snoozedForSession.value = true;
    closed.value = true;
  }

  function dismissForever(): void {
    if (preview.value) {
      previewClosed.value = true;
      return;
    }
    if (keys.value) {
      dismissOfflineOnboardingForever(keys.value.permanent);
    }
    permanentlyDismissed.value = true;
    closed.value = true;
  }

  function openSettings(): void {
    closeAndSnooze();
    void navigateTo("/offline");
  }

  function finishSaved(): void {
    stopSubscription();
    if (preview.value) {
      previewClosed.value = true;
    } else {
      closed.value = true;
    }
  }

  function messageForOutcome(kind: string): string {
    if (kind === "temporary_refusal") return t("offline.settings.error_temporary");
    if (kind === "final_refusal") return t("offline.settings.error_final");
    if (kind === "session_unverified") return t("offline.settings.error_session");
    if (kind === "invalid_request") return t("offline.settings.error_invalid");
    return t("offline.settings.toast_failed_save");
  }

  async function saveCurrentCollection(): Promise<void> {
    const target = targetCollection.value;
    const client = offline.getClient();
    if (!target || !client || mode.value === "saving") return;
    mode.value = "saving";
    errorMessage.value = "";
    progress.value = 0;
    filesReady.value = false;
    filesSyncing.value = false;
    savedChecked.value = true;
    savingCollectionId = target.id;

    stopSubscription();
    unsubscribe = client.subscribe(collectionId => {
      if (collectionId === savingCollectionId) {
        void refreshProgress(collectionId);
      }
    });

    try {
      if (typeof navigator !== "undefined" && navigator.storage?.persist) {
        // Best effort: ask the browser to keep the copy out of eviction.
        void navigator.storage.persist().catch(() => false);
      }
      await offline.setActiveCollection(target.id).catch(() => undefined);
      const outcome = await client.saveCollection(target.id);
      if (outcome.kind === "confirmed" && outcome.applied) {
        await refreshProgress(target.id);
        await refreshSavedCollections();
        void offline.refresh();
        mode.value = "saved";
      } else {
        mode.value = "error";
        errorMessage.value = messageForOutcome(outcome.kind);
      }
    } catch {
      mode.value = "error";
      errorMessage.value = t("offline.settings.toast_failed_save");
    }
  }

  watch(
    () => offline.ready.value,
    ready => {
      if (ready) {
        void refreshSavedCollections();
      }
    },
    { immediate: true }
  );

  watch(
    () => authCtx.user?.id,
    () => {
      refreshDismissalFlags();
      savedChecked.value = false;
      void refreshSavedCollections();
    },
    { immediate: true }
  );

  watch(
    () => offline.state.value?.saved,
    saved => {
      if (saved && mode.value !== "saved" && !preview.value) {
        void refreshSavedCollections();
      }
    }
  );

  watch([visible, mode], async ([open, currentMode]) => {
    if (typeof document === "undefined") return;
    document.documentElement.style.overflow = open ? "hidden" : "";
    if (open && currentMode !== "saved") {
      await nextTick();
      const element = primaryButton.value?.$el as HTMLElement | undefined;
      element?.focus?.();
    }
  });

  function handleKeydown(event: KeyboardEvent): void {
    if (!visible.value || event.key !== "Escape") return;
    if (mode.value === "saving") return;
    closeAndSnooze();
  }

  onMounted(() => {
    standalone.value = isStandalonePwa();
    refreshDismissalFlags();
    window.addEventListener("keydown", handleKeydown);
    if (collections.value.length === 0 && isOnline.value) {
      void loadCollections();
    }
    void refreshSavedCollections();
  });

  onUnmounted(() => {
    stopSubscription();
    window.removeEventListener("keydown", handleKeydown);
    if (typeof document !== "undefined") {
      document.documentElement.style.overflow = "";
    }
  });
</script>

<template>
  <Teleport to="body">
    <div
      v-if="visible"
      class="offline-shell offline-onboarding-backdrop fixed inset-0 z-[70] flex items-end justify-center bg-black/55 p-0 backdrop-blur-[2px] sm:items-center sm:p-4"
      data-testid="offline-onboarding"
    >
      <section
        role="dialog"
        aria-modal="true"
        aria-labelledby="offline-onboarding-title"
        class="offline-onboarding-sheet flex max-h-[92svh] w-full max-w-xl flex-col overflow-hidden rounded-t-[1.75rem] border border-b-0 border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] text-[color:var(--offline-text)] shadow-2xl sm:rounded-3xl sm:border-b"
      >
        <div class="offline-ink-panel p-5 sm:px-7 sm:py-6">
          <div class="flex items-start justify-between gap-4">
            <div class="flex items-center gap-3">
              <span class="grid size-11 place-items-center rounded-2xl bg-white/10">
                <MdiCloudDownloadOutline class="size-6" aria-hidden="true" />
              </span>
              <div class="offline-gauge" aria-hidden="true">
                <span data-lit="true" />
                <span data-lit="true" />
                <span data-lit="true" />
                <span :data-lit="mode === 'saved' || mode === 'saving' ? 'true' : undefined" />
                <span :data-lit="mode === 'saved' ? 'true' : undefined" />
              </div>
            </div>
            <svg
              viewBox="0 0 132 76"
              class="h-16 w-28 shrink-0 text-current opacity-90 sm:h-[4.5rem] sm:w-32"
              fill="none"
              aria-hidden="true"
            >
              <path
                d="M30 28h72a8 8 0 0 1 8 8v26a8 8 0 0 1-8 8H30a8 8 0 0 1-8-8V36a8 8 0 0 1 8-8Z"
                stroke="currentColor"
                stroke-width="2"
              />
              <path d="M48 28v-6a8 8 0 0 1 8-8h20a8 8 0 0 1 8 8v6" stroke="currentColor" stroke-width="2" />
              <path d="M22 48h88" stroke="currentColor" stroke-width="2" stroke-dasharray="4 5" opacity=".55" />
              <path d="M40 56h18M40 62h28" stroke="currentColor" stroke-width="2" stroke-linecap="round" opacity=".7" />
              <circle cx="98" cy="59" r="9" stroke="currentColor" stroke-width="2" />
              <path
                d="M94 59.5l3 3 5-6"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
              <path
                d="M108 16c5 4 8 10 8 17"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                opacity=".35"
              />
              <path
                d="M113 23c2 2 3 4 3 7"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                opacity=".55"
              />
              <path
                d="M14 24l12 12M26 24L14 36"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                opacity=".7"
              />
            </svg>
          </div>
          <h2
            id="offline-onboarding-title"
            class="offline-display mt-4 text-[1.65rem] font-bold leading-[1.1] sm:text-3xl"
          >
            {{ t("offline.onboarding.title") }}
          </h2>
          <p class="mt-2 max-w-md text-sm leading-relaxed opacity-85">
            {{ t("offline.onboarding.body") }}
          </p>
        </div>

        <div class="min-h-0 flex-1 overflow-y-auto p-5 sm:px-7 sm:py-6">
          <template v-if="mode === 'saved'">
            <div class="flex items-start gap-3">
              <MdiCheckCircleOutline class="mt-0.5 size-6 shrink-0 text-[color:var(--offline-ok)]" aria-hidden="true" />
              <div class="min-w-0">
                <p class="offline-display text-lg font-semibold">{{ t("offline.onboarding.saved_title") }}</p>
                <p class="mt-1 text-sm leading-relaxed text-[color:var(--offline-muted)]">
                  {{ t("offline.onboarding.saved_body", { collection: targetCollection?.name ?? "" }) }}
                </p>
                <p
                  v-if="filesSyncing && !filesReady"
                  class="mt-2 text-sm text-[color:var(--offline-muted)]"
                  data-testid="offline-onboarding-files-progress"
                >
                  {{
                    t("offline.onboarding.saved_files_syncing", {
                      committed: committedFiles,
                      required: requiredFiles,
                    })
                  }}
                </p>
              </div>
            </div>
          </template>
          <template v-else>
            <ul class="space-y-3.5">
              <li class="flex items-start gap-3">
                <span
                  class="grid size-9 shrink-0 place-items-center rounded-xl bg-[color:var(--offline-selection)] text-[color:var(--offline-text)]"
                >
                  <MdiBookOpenPageVariantOutline class="size-5" aria-hidden="true" />
                </span>
                <div class="min-w-0">
                  <p class="text-sm font-semibold">{{ t("offline.onboarding.facts.read_title") }}</p>
                  <p class="text-sm leading-snug text-[color:var(--offline-muted)]">
                    {{ t("offline.onboarding.facts.read_body") }}
                  </p>
                </div>
              </li>
              <li class="flex items-start gap-3">
                <span
                  class="grid size-9 shrink-0 place-items-center rounded-xl bg-[color:var(--offline-selection)] text-[color:var(--offline-text)]"
                >
                  <MdiCellphoneLock class="size-5" aria-hidden="true" />
                </span>
                <div class="min-w-0">
                  <p class="text-sm font-semibold">{{ t("offline.onboarding.facts.local_title") }}</p>
                  <p class="text-sm leading-snug text-[color:var(--offline-muted)]">
                    {{ t("offline.onboarding.facts.local_body") }}
                  </p>
                </div>
              </li>
              <li class="flex items-start gap-3">
                <span
                  class="grid size-9 shrink-0 place-items-center rounded-xl bg-[color:var(--offline-selection)] text-[color:var(--offline-text)]"
                >
                  <MdiPencilOffOutline class="size-5" aria-hidden="true" />
                </span>
                <div class="min-w-0">
                  <p class="text-sm font-semibold">{{ t("offline.onboarding.facts.readonly_title") }}</p>
                  <p class="text-sm leading-snug text-[color:var(--offline-muted)]">
                    {{ t("offline.onboarding.facts.readonly_body") }}
                  </p>
                </div>
              </li>
            </ul>

            <div
              v-if="mode === 'saving'"
              class="mt-5 rounded-2xl border border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] p-4"
              role="status"
              data-testid="offline-onboarding-progress"
            >
              <div class="flex items-center gap-2 text-sm font-medium">
                <MdiLoading class="size-4 animate-spin" aria-hidden="true" />
                {{ t("offline.onboarding.saving") }}
              </div>
              <div class="offline-meter mt-3" aria-hidden="true">
                <div class="offline-meter__fill" :style="{ width: `${progress || 8}%` }" />
              </div>
              <p v-if="requiredFiles > 0" class="mt-2 text-xs text-[color:var(--offline-muted)]">
                {{ t("offline.onboarding.files_progress", { committed: committedFiles, required: requiredFiles }) }}
              </p>
            </div>

            <div
              v-else-if="mode === 'error'"
              class="offline-callout offline-callout-danger mt-5 rounded-2xl p-4 text-sm"
              role="alert"
            >
              {{ errorMessage }}
            </div>
          </template>
        </div>

        <div
          class="border-t border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] px-5 pb-[max(1.25rem,env(safe-area-inset-bottom))] pt-4 sm:px-7 sm:pb-6"
        >
          <template v-if="mode === 'saved'">
            <Button class="h-11 w-full" data-testid="offline-onboarding-done" @click="finishSaved">
              {{ t("offline.onboarding.done") }}
            </Button>
            <button
              type="button"
              class="mt-3 w-full text-center text-sm font-medium text-[color:var(--offline-action)] underline-offset-4 hover:underline"
              data-testid="offline-onboarding-open-settings"
              @click="
                () => {
                  finishSaved();
                  void navigateTo('/offline');
                }
              "
            >
              {{ t("offline.onboarding.open_settings") }}
            </button>
          </template>
          <template v-else>
            <Button
              ref="primaryButton"
              class="h-11 w-full"
              data-testid="offline-onboarding-save"
              :disabled="!targetCollection || mode === 'saving'"
              @click="saveCurrentCollection"
            >
              <MdiLoading v-if="mode === 'saving'" class="size-4 animate-spin" aria-hidden="true" />
              {{
                mode === "saving"
                  ? t("offline.onboarding.saving")
                  : targetCollection
                    ? t("offline.onboarding.save_collection", { collection: targetCollection.name })
                    : t("offline.onboarding.save_collection_generic")
              }}
            </Button>
            <Button
              variant="outline"
              class="mt-2.5 h-11 w-full"
              data-testid="offline-onboarding-configure"
              :disabled="mode === 'saving'"
              @click="openSettings"
            >
              {{ t("offline.onboarding.configure") }}
            </Button>
            <div class="mt-4 flex flex-wrap items-center justify-center gap-x-5 gap-y-2 text-sm">
              <button
                type="button"
                class="rounded px-1 py-2 font-medium text-[color:var(--offline-muted)] underline-offset-4 hover:text-[color:var(--offline-text)] hover:underline disabled:opacity-50"
                data-testid="offline-onboarding-later"
                :disabled="mode === 'saving'"
                @click="closeAndSnooze"
              >
                {{ t("offline.onboarding.later") }}
              </button>
              <button
                type="button"
                class="rounded px-1 py-2 font-medium text-[color:var(--offline-muted)] underline-offset-4 hover:text-[color:var(--offline-text)] hover:underline disabled:opacity-50"
                data-testid="offline-onboarding-opt-out"
                :disabled="mode === 'saving'"
                @click="dismissForever"
              >
                {{ t("offline.onboarding.opt_out") }}
              </button>
            </div>
          </template>
        </div>
      </section>
    </div>
  </Teleport>
</template>
