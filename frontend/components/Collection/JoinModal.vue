<template>
  <BaseModal :dialog-id="DialogID.JoinCollection" :title="$t('components.collection.join_modal.title')" hide-footer>
    <form class="flex min-w-0 flex-col gap-2" @submit.prevent="join()">
      <FormTextField
        v-model="form.inviteCode"
        :trigger-focus="focused"
        :autofocus="true"
        :required="true"
        :label="$t('components.collection.join_modal.invite_code_label')"
      />

      <div class="mt-2 flex flex-col">
        <span class="text-sm text-muted-foreground">
          {{ $t("components.collection.join_modal.invites_should_look_like") }}
        </span>
        <div>
          <Badge variant="outline"> AYQ4W4K5MT4CZOPB2PZRCZ4PTY </Badge>
          <Badge variant="outline"> {{ `${domain}?token=AYQ4W4K5MT4CZOPB2PZRCZ4PTY` }} </Badge>
        </div>
      </div>

      <Button
        v-if="!isCloud"
        type="button"
        class="mt-2"
        variant="outline"
        @click="openDialog(DialogID.CreateCollection)"
      >
        {{ $t("components.collection.join_modal.no_invite_code_create_one") }}
      </Button>

      <div class="mt-2 flex flex-row-reverse">
        <Button :disabled="loading" type="submit">{{ $t("components.collection.join_modal.join") }}</Button>
      </div>
    </form>
  </BaseModal>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { toast } from "@/components/ui/sonner";
  import BaseModal from "@/components/App/CreateModal.vue";
  import { useDialog } from "~/components/ui/dialog-provider";
  import FormTextField from "~/components/Form/TextField.vue";
  import { Button } from "~/components/ui/button";
  import { Badge } from "~/components/ui/badge";
  import { useUserApi } from "~/composables/use-api";
  import { useCollections } from "~/composables/use-collections";
  import { useAppStatus } from "~/composables/use-app-status";
  import {
    clearStoredOwnerInvitationToken,
    isOwnerInvitationToken,
    readOwnerInvitationTokenFromHash,
  } from "~/lib/owner-invitation";

  const { t } = useI18n();
  const { isCloud } = useAppStatus();

  const { activeDialog, closeDialog, openDialog, registerOpenDialogCallback } = useDialog();

  const loading = ref(false);
  const focused = ref(false);

  const form = reactive({ inviteCode: "" });

  const api = useUserApi();
  const collections = useCollections();

  const domain = window.location.protocol + "//" + window.location.host;

  const redirectTo = ref("");
  // Holds invite code from dialog params until the watcher applies it on open
  const pendingInviteCode = ref("");

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.JoinCollection, params => {
      redirectTo.value = params?.redirectTo || "";
      pendingInviteCode.value = params?.inviteCode || "";
    });

    onUnmounted(cleanup);
  });

  watch(
    () => activeDialog.value,
    active => {
      if (active && active === DialogID.JoinCollection) {
        form.inviteCode = pendingInviteCode.value;
        pendingInviteCode.value = "";
        focused.value = true;
      }
    }
  );

  async function join() {
    if (loading.value) {
      toast.error(t("components.collection.join_modal.toast.already_joining"));
      return;
    }

    if (!form.inviteCode || form.inviteCode.trim().length === 0) {
      toast.error(t("components.collection.join_modal.toast.please_enter_valid_join_code"));
      return;
    }

    const rawCode = form.inviteCode.trim();
    const hashOwnerToken = rawCode.includes("#owner-invitation=")
      ? readOwnerInvitationTokenFromHash(`#${rawCode.split("#owner-invitation=")[1] ?? ""}`)
      : null;

    // remove everything before the first '?' character
    const code = hashOwnerToken
      ? hashOwnerToken
      : rawCode.includes("?")
        ? rawCode.split("?")[1]?.replace("token=", "").trim()
        : rawCode;

    const ownerCode = isOwnerInvitationToken(code);
    if (!code || (!ownerCode && code.length !== 26)) {
      toast.error(t("components.collection.join_modal.toast.please_enter_valid_join_code"));
      return;
    }

    loading.value = true;

    const {
      data,
      error,
      status: httpStatus,
    } = ownerCode ? await api.group.acceptOwnerInvitation(code) : await api.group.acceptInvitation(code);

    if (error) {
      loading.value = false;
      if (ownerCode && (httpStatus === 403 || httpStatus === 400)) {
        clearStoredOwnerInvitationToken();
        toast.error(t("collection.owner_invitation.invalid"));
      } else {
        toast.error(t("components.collection.join_modal.toast.join_failed"));
      }
      return;
    }

    if (data) {
      if (ownerCode) {
        clearStoredOwnerInvitationToken();
        toast.success(t("collection.owner_invitation.accepted"));
      } else {
        toast.success(t("components.collection.join_modal.toast.join_success"));
      }
    }

    form.inviteCode = "";
    loading.value = false;

    closeDialog(DialogID.JoinCollection);
    if (data) {
      const joinedId = data.id;
      collections.set(joinedId);
      if (redirectTo.value === "") {
        // reload page to reflect joined collection
        window.location.reload();
      } else {
        window.location.href = redirectTo.value;
      }
    }
  }
</script>
