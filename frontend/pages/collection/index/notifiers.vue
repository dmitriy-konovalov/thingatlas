<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import { Button } from "@/components/ui/button";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { badgeVariants } from "@/components/ui/badge";
  import FormCheckbox from "~/components/Form/Checkbox.vue";
  import FormTextField from "~/components/Form/TextField.vue";
  import DateTime from "@/components/global/DateTime.vue";
  import MdiMegaphone from "~icons/mdi/megaphone";
  import MdiDelete from "~icons/mdi/delete";
  import MdiPencil from "~icons/mdi/pencil";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import type { NotifierCreate, NotifierOut } from "~~/lib/api/types/data-contracts";
  import { useAppStatus } from "~/composables/use-app-status";
  import { isBrowserOffline } from "~/lib/offline/guard";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t } = useI18n();
  const { isCloud } = useAppStatus();
  const { selectedCollection } = useCollections();

  useHead({ title: () => t("collection.tabs.notifiers") });

  const api = useUserApi();
  const offline = useOfflineMode();
  const confirm = useConfirm();
  const { openDialog, closeDialog } = useDialog();

  const notificationsOnlineOnly = computed(() => {
    if (isBrowserOffline()) {
      return true;
    }
    const state = offline.state.value;
    if (!state || !state.saved) {
      return false;
    }
    return state.status !== "online" || state.accessStatus !== "confirmed" || offline.isReadOnly.value;
  });

  function refuseOfflineNotificationChange(): boolean {
    if (!notificationsOnlineOnly.value) {
      return false;
    }
    toast.error(t("offline.maintenance.notifications_online_only"));
    return true;
  }

  const isOwner = computed(() => selectedCollection.value?.role === "owner");
  const hostedRemindersEnabled = ref(false);
  const hostedLoading = ref(false);
  const hostedSaving = ref(false);
  const hostedError = ref(false);

  const loadHostedSettings = async () => {
    if (!isCloud.value || !selectedCollection.value || !isOwner.value || notificationsOnlineOnly.value) {
      hostedRemindersEnabled.value = false;
      hostedError.value = false;
      return;
    }

    hostedLoading.value = true;
    hostedError.value = false;
    try {
      const result = await api.group.getNotificationSettings(selectedCollection.value.id);
      if (result.error || !result.data) {
        hostedError.value = true;
        return;
      }
      hostedRemindersEnabled.value = result.data.maintenanceRemindersEnabled;
    } finally {
      hostedLoading.value = false;
    }
  };

  const updateHostedSetting = async (enabled: boolean) => {
    if (refuseOfflineNotificationChange()) return;
    if (!isCloud.value || !selectedCollection.value || !isOwner.value || hostedSaving.value) return;
    hostedSaving.value = true;
    const previous = hostedRemindersEnabled.value;
    const fail = () => {
      hostedRemindersEnabled.value = previous;
      toast.error(t("collection.notifications.save_failed"));
    };
    hostedRemindersEnabled.value = enabled;
    try {
      const result = await api.group.updateNotificationSettings(
        { maintenanceRemindersEnabled: enabled },
        selectedCollection.value.id
      );
      if (result.error || !result.data) {
        fail();
        return;
      }
      hostedRemindersEnabled.value = result.data.maintenanceRemindersEnabled;
      toast.success(t(enabled ? "collection.notifications.enabled_toast" : "collection.notifications.disabled_toast"));
    } catch {
      fail();
    } finally {
      hostedSaving.value = false;
    }
  };

  watch(
    [() => selectedCollection.value?.id, isCloud, notificationsOnlineOnly],
    () => {
      if (isCloud.value && !notificationsOnlineOnly.value) {
        void loadHostedSettings();
      }
    },
    { immediate: true }
  );

  const notifiers = useAsyncData(async () => {
    if (isCloud.value || notificationsOnlineOnly.value) {
      return [];
    }
    const { data } = await api.notifiers.getAll();
    return data;
  });

  const targetID = ref("");
  const notifier = ref<NotifierCreate | null>(null);

  const openNotifierDialog = (v: NotifierOut | null) => {
    if (refuseOfflineNotificationChange()) return;
    if (v) {
      targetID.value = v.id;
      notifier.value = {
        name: v.name,
        url: v.url,
        isActive: v.isActive,
      };
    } else {
      targetID.value = "";
      notifier.value = {
        name: "",
        url: "",
        isActive: true,
      };
    }

    openDialog(DialogID.CreateNotifier);
  };

  const createNotifier = async () => {
    if (refuseOfflineNotificationChange() || !notifier.value) return;

    if (targetID.value) {
      await editNotifier();
      return;
    }

    const result = await api.notifiers.create({
      name: notifier.value.name,
      url: notifier.value.url || "",
      isActive: notifier.value.isActive,
    });

    if (result.error) {
      toast.error(t("profile.toast.failed_create_notifier"));
    }

    notifier.value = null;
    closeDialog(DialogID.CreateNotifier);
    await notifiers.refresh();
  };

  const editNotifier = async () => {
    if (refuseOfflineNotificationChange() || !notifier.value) return;

    const result = await api.notifiers.update(targetID.value, {
      name: notifier.value.name,
      url: notifier.value.url || "",
      isActive: notifier.value.isActive,
    });

    if (result.error) {
      toast.error(t("profile.toast.failed_update_notifier"));
    }

    notifier.value = null;
    targetID.value = "";
    closeDialog(DialogID.CreateNotifier);
    await notifiers.refresh();
  };

  const deleteNotifier = async (id: string) => {
    if (refuseOfflineNotificationChange()) return;
    const result = await confirm.open(t("profile.delete_notifier_confirm"));

    if (result.isCanceled) return;

    const { error } = await api.notifiers.delete(id);

    if (error) {
      toast.error(t("profile.toast.failed_delete_notifier"));
      return;
    }

    await notifiers.refresh();
  };

  const testNotifier = async () => {
    if (refuseOfflineNotificationChange() || !notifier.value) return;

    const { error } = await api.notifiers.test(notifier.value.url);

    if (error) {
      toast.error(t("profile.toast.failed_test_notifier"));
      return;
    }

    toast.success(t("profile.toast.notifier_test_success"));
  };
</script>

<template>
  <div
    v-if="notificationsOnlineOnly"
    role="status"
    data-testid="notifications-online-only"
    class="mb-4 rounded-md border bg-card p-4 text-sm text-muted-foreground"
  >
    {{ $t("offline.maintenance.notifications_online_only") }}
  </div>
  <div v-if="isCloud" class="space-y-4" data-testid="hosted-notifications">
    <div v-if="!isOwner" class="rounded-md border bg-card p-4 text-sm text-muted-foreground">
      {{ $t("collection.notifications.owner_only") }}
    </div>
    <div v-else class="rounded-md border bg-card p-4">
      <header class="mb-3 flex items-center gap-2">
        <MdiMegaphone class="-mt-1" />
        <div>
          <h2 class="text-lg font-semibold">{{ $t("collection.notifications.title") }}</h2>
          <p class="text-sm text-muted-foreground">{{ $t("collection.notifications.description") }}</p>
        </div>
      </header>
      <div v-if="hostedLoading" class="text-sm text-muted-foreground">
        {{ $t("global.loading") }}
      </div>
      <div v-else-if="hostedError" class="text-sm text-destructive">
        {{ $t("collection.notifications.load_failed") }}
      </div>
      <FormCheckbox
        v-else
        :model-value="hostedRemindersEnabled"
        :label="$t('collection.notifications.enable')"
        :disabled="hostedSaving || notificationsOnlineOnly"
        data-testid="hosted-maintenance-reminders-toggle"
        @update:model-value="updateHostedSetting"
      />
    </div>
  </div>

  <div v-if="!isCloud" class="space-y-4">
    <Dialog :dialog-id="DialogID.CreateNotifier">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("profile.notifier_modal", { type: notifier != null }) }}</DialogTitle>
        </DialogHeader>

        <form @submit.prevent="createNotifier">
          <template v-if="notifier">
            <FormTextField v-model="notifier.name" :label="$t('global.title')" class="mb-2" />
            <FormTextField v-model="notifier.url" :label="$t('profile.url')" class="mb-2" />
            <div class="max-w-[100px]">
              <FormCheckbox v-model="notifier.isActive" :label="$t('profile.enabled')" />
            </div>
          </template>
          <div class="mt-4 flex justify-between gap-2">
            <DialogFooter class="flex w-full">
              <Button variant="secondary" :disabled="!(notifier && notifier.url)" type="button" @click="testNotifier">
                {{ $t("profile.test") }}
              </Button>
              <div class="grow" />
              <Button type="submit">{{ $t("global.submit") }}</Button>
            </DialogFooter>
          </div>
        </form>
      </DialogContent>
    </Dialog>

    <div class="rounded-md border bg-card p-4">
      <header class="mb-2 flex items-center gap-2">
        <MdiMegaphone class="-mt-1" />
        <div>
          <h2 class="text-lg font-semibold">{{ $t("profile.notifiers") }}</h2>
          <p class="text-sm text-muted-foreground">{{ $t("profile.notifiers_sub") }}</p>
        </div>
      </header>

      <div v-if="notifiers.data.value" class="mx-1 divide-y rounded-md border">
        <p v-if="notifiers.data.value.length === 0" class="p-2 text-center text-sm">
          {{ $t("profile.no_notifiers") }}
        </p>
        <article v-for="n in notifiers.data.value" v-else :key="n.id" class="p-2">
          <div class="flex flex-wrap items-center gap-2">
            <p class="mr-auto text-lg">{{ n.name }}</p>
            <TooltipProvider :delay-duration="0" class="flex justify-end gap-2">
              <Tooltip>
                <TooltipTrigger>
                  <Button
                    variant="destructive"
                    size="icon"
                    :disabled="notificationsOnlineOnly"
                    @click="deleteNotifier(n.id)"
                  >
                    <MdiDelete />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("global.delete") }}</TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger>
                  <Button
                    variant="outline"
                    size="icon"
                    :disabled="notificationsOnlineOnly"
                    @click="openNotifierDialog(n)"
                  >
                    <MdiPencil />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("global.edit") }}</TooltipContent>
              </Tooltip>
            </TooltipProvider>
          </div>
          <div class="flex flex-wrap justify-between py-1 text-sm">
            <p>
              <span v-if="n.isActive" :class="badgeVariants()">{{ $t("profile.active") }}</span>
              <span v-else :class="badgeVariants({ variant: 'destructive' })">{{ $t("profile.inactive") }}</span>
            </p>
            <p>
              {{ $t("global.created") }}
              <DateTime format="relative" datetime-type="time" :date="n.createdAt" />
            </p>
          </div>
        </article>
      </div>

      <div class="mt-4">
        <Button
          variant="secondary"
          size="sm"
          :disabled="notificationsOnlineOnly"
          data-testid="create-notifier"
          @click="openNotifierDialog(null)"
        >
          {{ $t("global.create") }}
        </Button>
      </div>
    </div>
  </div>
</template>
