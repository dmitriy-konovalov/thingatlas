<template>
  <BaseModal
    :dialog-id="DialogID.ConfirmPreparation"
    :title="$t('components.collection.preparation.title')"
    hide-footer
  >
    <p class="text-sm text-muted-foreground">
      {{ $t("components.collection.preparation.message") }}
    </p>
    <div class="mt-4 flex flex-row-reverse">
      <Button :disabled="loading" @click="confirm()">
        {{ $t("components.collection.preparation.confirm") }}
      </Button>
    </div>
  </BaseModal>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { toast } from "@/components/ui/sonner";
  import BaseModal from "@/components/App/CreateModal.vue";
  import { useDialog } from "~/components/ui/dialog-provider";
  import { Button } from "~/components/ui/button";
  import { useUserApi } from "~/composables/use-api";
  import { useCollections } from "~/composables/use-collections";

  const { t } = useI18n();
  const { registerOpenDialogCallback } = useDialog();
  const api = useUserApi();
  const collections = useCollections();

  const loading = ref(false);
  const invitationId = ref("");

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.ConfirmPreparation, params => {
      invitationId.value = params.invitationId;
    });
    onUnmounted(cleanup);
  });

  async function confirm() {
    if (loading.value || !invitationId.value) return;
    loading.value = true;
    const { data, error } = await api.group.confirmPreparation(invitationId.value);
    loading.value = false;
    if (error || !data) {
      toast.error(t("components.collection.join_modal.toast.join_failed"));
      return;
    }
    collections.set(data.id);
    window.location.assign("/home");
  }
</script>
