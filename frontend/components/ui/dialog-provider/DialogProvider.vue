<script setup lang="ts">
  import { ref, reactive, computed } from 'vue';
  import { useI18n } from 'vue-i18n';
  import {
    provideDialogContext,
    type DialogID,
    type DialogParamsMap,
  } from './utils';
  import { isOnlineOnlyDialogId, isPreparedOfflineOnlineOnlyBlocked, isWriteDialogId } from '~~/lib/offline/guard';
  import { useOfflineMode } from '~/composables/use-offline-mode';
  import { toast } from '@/components/ui/sonner';

  const offline = useOfflineMode();
  const { t } = useI18n();

  const activeDialog = ref<DialogID | null>(null);
  const activeAlerts = reactive<string[]>([]);
  const openDialogCallbacks = new Map<DialogID, (params: any) => void>();

  // onClose for the currently-open dialog (only one dialog can be active)
  let activeOnCloseCallback: ((result?: any) => void) | undefined;

  const registerOpenDialogCallback = <T extends DialogID>(
    dialogId: T,
    callback: (params?: T extends keyof DialogParamsMap ? DialogParamsMap[T] : undefined) => void
  ) => {
    openDialogCallbacks.set(dialogId, callback as (params: any) => void);
    return () => {
      openDialogCallbacks.delete(dialogId);
    };
  };

  const openDialog = <T extends DialogID>(dialogId: T, options?: any) => {
    if (activeAlerts.length > 0) return;
    if (isWriteDialogId(dialogId) && offline.isReadOnly.value) {
      toast.error(t("offline.read_only_action"));
      return;
    }
    if (isOnlineOnlyDialogId(dialogId) && isPreparedOfflineOnlineOnlyBlocked(offline.state.value)) {
      toast.error(t("offline.online_only_action"));
      return;
    }

    activeDialog.value = dialogId;
    activeOnCloseCallback = options?.onClose;

    const openCallback = openDialogCallbacks.get(dialogId);
    if (openCallback) {
      openCallback(options?.params);
    }
  };

  function closeDialog(dialogId?: DialogID, result?: any) {
    // No dialogId passed -> close current active dialog without result
    if (!dialogId) {
      if (activeDialog.value) {
        // call onClose (if any) with no result
        activeOnCloseCallback?.(undefined);
        activeOnCloseCallback = undefined;
      }
      activeDialog.value = null;
      return;
    }

    // dialogId passed -> if it's the active dialog, call onClose with result
    if (activeDialog.value && activeDialog.value === dialogId) {
      activeOnCloseCallback?.(result);
      activeOnCloseCallback = undefined;
      activeDialog.value = null;
    }
  }

  const addAlert = (alertId: string) => {
    activeAlerts.push(alertId);
  };

  const removeAlert = (alertId: string) => {
    const index = activeAlerts.indexOf(alertId);
    if (index !== -1) activeAlerts.splice(index, 1);
  };

  // Provide context to child components
  provideDialogContext({
    activeDialog: computed(() => activeDialog.value),
    registerOpenDialogCallback,
    openDialog,
    closeDialog,
    activeAlerts: computed(() => activeAlerts),
    addAlert,
    removeAlert,
  });
</script>

<template>
  <slot />
</template>
