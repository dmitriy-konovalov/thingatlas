<template>
  <div id="app">
    <!--
    Confirmation Modal is a singleton used by all components so we render
    it here to ensure it's always available. Possibly could move this further
    up the tree
    -->
    <ModalConfirm />
    <OutdatedModal v-if="status" :status="status" />
    <EntityCreateModal />
    <WipeInventoryDialog />
    <TagCreateModal />
    <ItemBarcodeModal />
    <AppQuickMenuModal :actions="quickMenuActions" />
    <AppScannerModal />
    <AppOfflineOnboarding />
    <CollectionCreateModal />
    <CollectionJoinModal />
    <CollectionConfirmPreparationModal />
    <CollectionInviteCreateModal />
    <SidebarProvider :default-open="sidebarDefaultOpen">
      <Sidebar collapsible="icon">
        <SidebarHeader class="items-center">
          <SidebarGroupLabel class="text-base group-data-[collapsible=icon]:hidden">
            <a v-if="isCloud" data-testid="cabinet-home-link" :href="cabinetHomeURL" class="truncate hover:underline">{{
              accountLabel
            }}</a>
            <template v-else>{{ $t("global.welcome", { username: username }) }}</template>
          </SidebarGroupLabel>
          <CollectionSelector />

          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <SidebarMenuButton
                class="flex justify-center bg-primary text-primary-foreground drop-shadow-md hover:bg-primary/90 active:bg-primary/90 active:text-primary-foreground disabled:pointer-events-none disabled:opacity-50 group-data-[collapsible=icon]:justify-start"
                :tooltip="$t('global.create')"
                hotkey="Shortcut: Ctrl+`"
                :disabled="offlineReadOnly"
                :aria-disabled="offlineReadOnly"
              >
                <MdiPlus />
                <span>
                  {{ $t("global.create") }}
                </span>
              </SidebarMenuButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent class="z-40 min-w-[var(--reka-dropdown-menu-trigger-width)]">
              <DropdownMenuItem
                v-for="btn in dropdown"
                :key="btn.id"
                class="group cursor-pointer text-lg"
                @click="
                  () => {
                    if (btn.dialogId === DialogID.CreateEntity) {
                      if (btn.id == 0)
                        // create item
                        openDialog(btn.dialogId, { params: { baseType: 'item' } });
                      else if (btn.id == 1)
                        // create location
                        openDialog(btn.dialogId, { params: { baseType: 'location' } });
                    } else {
                      openDialog(btn.dialogId as NoParamDialogIDs);
                    }
                  }
                "
              >
                {{ btn.name.value }}
                <Shortcut
                  v-if="btn.shortcut"
                  class="invisible ml-auto group-hover:visible"
                  :keys="btn.shortcut.replace('Shift', '⇧').split('+')"
                />
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </SidebarHeader>

        <SidebarContent>
          <SidebarGroup>
            <SidebarMenu>
              <template v-for="n in visibleNav" :key="n.id">
                <SidebarMenuItem v-if="!n.collapsible" :key="n.id">
                  <SidebarMenuLink
                    :href="n.to"
                    :class="{
                      'nav-active bg-accent text-accent-foreground': n.active?.value,
                      'text-nowrap': typeof locale === 'string' && locale.startsWith('zh-'),
                    }"
                    :tooltip="n.name.value"
                  >
                    <component :is="n.icon" />
                    <span>{{ n.name.value }}</span>
                  </SidebarMenuLink>
                </SidebarMenuItem>

                <Collapsible v-else default-open class="group/collapsible">
                  <SidebarMenuItem>
                    <SidebarMenuItem class="flex gap-1">
                      <SidebarMenuLink
                        :href="n.to"
                        :class="{
                          'nav-active bg-accent text-accent-foreground': n.active?.value,
                          'text-nowrap': typeof locale === 'string' && locale.startsWith('zh-'),
                        }"
                        :tooltip="n.name.value"
                      >
                        <component :is="n.icon" />
                        <span>{{ n.name.value }}</span>
                      </SidebarMenuLink>
                      <CollapsibleTrigger as-child>
                        <SidebarMenuButton class="flex size-12 items-center justify-center">
                          <MdiChevronRight
                            class="transition-transform duration-200 group-data-[state=open]/collapsible:rotate-90"
                          />
                        </SidebarMenuButton>
                      </CollapsibleTrigger>
                    </SidebarMenuItem>
                    <CollapsibleContent>
                      <SidebarMenuSub>
                        <SidebarMenuSubItem v-for="c in n.collapsible" :key="c.id">
                          <SidebarMenuLink
                            :href="c.to"
                            :class="{
                              'nav-active bg-accent text-accent-foreground': c.active?.value,
                              'text-nowrap': typeof locale === 'string' && locale.startsWith('zh-'),
                              'h-min py-0': true,
                            }"
                            :tooltip="c.name.value"
                          >
                            <span>{{ c.name.value }}</span>
                          </SidebarMenuLink>
                        </SidebarMenuSubItem>
                      </SidebarMenuSub>
                    </CollapsibleContent>
                  </SidebarMenuItem>
                </Collapsible>
              </template>

              <!-- makes scanner accessible easily if using legacy header -->
              <SidebarMenuItem v-if="preferences.displayLegacyHeader">
                <SidebarMenuButton
                  :class="{
                    'text-nowrap': typeof locale === 'string' && locale.startsWith('zh-'),
                  }"
                  :tooltip="$t('menu.scanner')"
                  @click.prevent="openDialog(DialogID.Scanner)"
                >
                  <MdiQrcodeScan />
                  <span>{{ $t("menu.scanner") }}</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroup>
        </SidebarContent>

        <SidebarFooter>
          <SidebarMenuButton
            class="flex justify-center group-data-[collapsible=icon]:justify-start group-data-[collapsible=icon]:bg-destructive group-data-[collapsible=icon]:text-destructive-foreground group-data-[collapsible=icon]:shadow-sm group-data-[collapsible=icon]:hover:bg-destructive/90"
            :tooltip="$t('global.sign_out')"
            data-testid="logout-button"
            @click="logout"
          >
            <MdiLogout />
            <span>
              {{ $t("global.sign_out") }}
            </span>
          </SidebarMenuButton>
        </SidebarFooter>

        <SidebarRail />
      </Sidebar>
      <SidebarInset class="min-h-dvh max-w-full overflow-hidden bg-background-accent">
        <div class="relative flex h-full flex-col justify-center">
          <div v-if="preferences.displayLegacyHeader">
            <AppHeaderDecor class="-mt-10 hidden lg:block" />
            <SidebarTrigger class="absolute left-2 top-2 hidden lg:flex" variant="default" />
          </div>
          <!-- Keep this height in sync with --header-height-mobile; the item and location edit toolbars offset from it. -->
          <div
            class="app-header sticky top-0 z-20 flex h-[var(--header-height-mobile)] translate-y-[-0.5px] items-center gap-2 bg-secondary p-2 shadow-md sm:h-[var(--header-height)]"
            :class="{
              'lg:hidden': preferences.displayLegacyHeader,
            }"
          >
            <SidebarTrigger variant="default" class="size-11 shrink-0 sm:size-9" />
            <NuxtLink to="/home" class="shrink-0">
              <AppBrandLogo variant="full" surface="--secondary" class="hidden h-6 w-auto sm:block" />
              <AppBrandLogo variant="mark" surface="--secondary" class="size-6 sm:hidden" />
            </NuxtLink>
            <div class="ml-auto flex min-w-0 grow items-center justify-end gap-2">
              <Input
                v-model:model-value="search"
                class="h-11 min-w-0 grow sm:h-9 sm:max-w-sm"
                :placeholder="$t('global.search')"
                :aria-label="$t('global.search')"
                type="search"
                @keyup.enter="triggerSearch"
              />
              <Button
                size="icon"
                class="size-11 shrink-0 sm:size-9"
                :aria-label="$t('global.search')"
                @click="triggerSearch"
              >
                <MdiMagnify />
              </Button>
              <Button
                size="icon"
                class="size-11 shrink-0 sm:size-9"
                :aria-label="$t('menu.scanner')"
                @click="openScanner"
              >
                <MdiQrcodeScan />
              </Button>
            </div>
          </div>

          <AppOfflineStatus />

          <nav
            class="flex gap-1 overflow-x-auto border-b border-border bg-card px-2 py-1 md:hidden"
            aria-label="Разделы коллекции на телефоне"
            data-testid="mobile-navigation"
          >
            <NuxtLink
              v-for="n in mobileNav"
              :key="n.id"
              :to="n.to"
              class="flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-sm font-medium text-muted-foreground hover:bg-accent hover:text-accent-foreground"
              :class="{ 'nav-active bg-accent text-accent-foreground': n.active?.value }"
            >
              <component :is="n.icon" class="size-4" />
              <span>{{ n.name.value }}</span>
            </NuxtLink>
          </nav>

          <div
            v-if="blockedNotice"
            role="status"
            data-testid="collection-access-notice"
            class="mx-3 mt-3 flex flex-col gap-3 rounded-md border p-3 text-sm sm:mx-6 sm:flex-row sm:items-center"
            :class="blockedNoticeClass"
          >
            <div class="min-w-0 grow">
              <StatusIndicator
                :status="selectedCollection?.commercialStatus"
                :closure="selectedCollection?.closure?.state"
              />
              <p class="mt-1 text-muted-foreground">
                {{ $t(blockedNotice.bodyKey) }}
              </p>
            </div>
            <div class="flex shrink-0 flex-wrap gap-2">
              <Button size="sm" variant="secondary" @click="openCollectionSettings">
                {{ $t("collection.availability.manage") }}
              </Button>
              <Button v-if="exportAvailable" size="sm" @click="openCollectionTools">
                {{ $t("collection.availability.download") }}
              </Button>
            </div>
          </div>

          <div
            v-if="offlineUnavailable && !offlineSettingsRoute"
            role="status"
            data-testid="offline-collection-unavailable"
            class="offline-shell mx-auto mt-4 w-[calc(100%-1.5rem)] max-w-xl rounded-2xl border border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] p-6 text-center shadow-sm sm:mt-8"
          >
            <span
              class="mx-auto grid size-12 place-items-center rounded-2xl bg-[color:var(--offline-canvas)] text-[color:var(--offline-muted)]"
            >
              <MdiCloudOffOutline class="size-6" aria-hidden="true" />
            </span>
            <p class="offline-display mt-3 text-lg font-semibold text-[color:var(--offline-text)]">
              {{ $t("offline.unavailable.title") }}
            </p>
            <p class="mx-auto mt-1 max-w-sm text-sm leading-relaxed text-[color:var(--offline-muted)]">
              {{ $t("offline.collection_unavailable") }}
            </p>
            <Button as-child class="mt-4 h-10 px-4">
              <NuxtLink to="/offline">{{ $t("offline.unavailable.open") }}</NuxtLink>
            </Button>
          </div>
          <div
            v-else-if="canRenderCollectionContent && collectionContentReady"
            :key="collectionContentKey"
            class="contents"
          >
            <slot />
          </div>
          <div class="grow" />
        </div>
      </SidebarInset>
    </SidebarProvider>
  </div>
</template>

<script lang="ts" setup>
  import { useI18n } from "vue-i18n";
  import { useTagStore } from "~/stores/tags";
  import { useLocationStore } from "~~/stores/locations";
  import { useEntityTypeStore } from "~~/stores/entityTypes";

  import MdiHome from "~icons/mdi/home";
  import MdiFileTree from "~icons/mdi/file-tree";
  import MdiTagMultiple from "~icons/mdi/tag-multiple";
  import MdiMagnify from "~icons/mdi/magnify";
  import MdiQrcodeScan from "~icons/mdi/qrcode-scan";
  import MdiAccount from "~icons/mdi/account";
  import MdiCog from "~icons/mdi/cog";
  import MdiWrench from "~icons/mdi/wrench";
  import MdiPlus from "~icons/mdi/plus";
  import MdiLogout from "~icons/mdi/logout";
  import MdiFileDocumentMultiple from "~icons/mdi/file-document-multiple";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiChevronRight from "~icons/mdi/chevron-right";

  import {
    Sidebar,
    SidebarContent,
    SidebarFooter,
    SidebarGroup,
    SidebarGroupLabel,
    SidebarHeader,
    SidebarInset,
    SidebarMenu,
    SidebarMenuSub,
    SidebarMenuSubItem,
    SidebarMenuButton,
    SidebarMenuItem,
    SidebarMenuLink,
    SidebarProvider,
    SidebarRail,
    SidebarTrigger,
  } from "@/components/ui/sidebar";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
  } from "@/components/ui/dropdown-menu";
  import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
  import { Shortcut } from "~/components/ui/shortcut";
  import { useDialog } from "~/components/ui/dialog-provider";
  import { Input } from "~/components/ui/input";
  import { Button } from "~/components/ui/button";
  import { toast } from "@/components/ui/sonner";
  import { DialogID, type NoParamDialogIDs } from "~/components/ui/dialog-provider/utils";
  import ModalConfirm from "~/components/ModalConfirm.vue";
  import OutdatedModal from "~/components/App/OutdatedModal.vue";
  import EntityCreateModal from "~/components/Entity/CreateModal.vue";
  import WipeInventoryDialog from "~/components/WipeInventoryDialog.vue";
  import TagCreateModal from "~/components/Tag/CreateModal.vue";
  import ItemBarcodeModal from "~/components/Item/BarcodeModal.vue";
  import AppQuickMenuModal from "~/components/App/QuickMenuModal.vue";
  import AppScannerModal from "~/components/App/ScannerModal.vue";
  import AppBrandLogo from "~/components/App/BrandLogo.vue";
  import AppHeaderDecor from "~/components/App/HeaderDecor.vue";
  import AppOfflineStatus from "~/components/App/OfflineStatus.vue";
  import AppOfflineOnboarding from "~/components/Offline/OfflineOnboarding.vue";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useConfirm } from "~/composables/use-confirm";
  import {
    isBrowserOffline,
    isPreparedOfflineOnlineOnlyBlocked,
    isPreparedOfflineOnlineOnlyRoute,
    isWriteOrAdminRoute,
    preparedOfflineOnlineOnlyRedirectPath,
    readOnlyRedirectPath,
  } from "~/lib/offline/guard";
  import CollectionSelector from "~/components/Collection/Selector.vue";
  import StatusIndicator from "~/components/Collection/StatusIndicator.vue";
  import { collectionIndependentPaths } from "~/composables/use-collections";
  import CollectionCreateModal from "~/components/Collection/CreateModal.vue";
  import CollectionJoinModal from "~/components/Collection/JoinModal.vue";
  import CollectionConfirmPreparationModal from "~/components/Collection/ConfirmPreparationModal.vue";
  import CollectionInviteCreateModal from "~/components/Collection/InviteCreateModal.vue";
  import { useAppStatus } from "~/composables/use-app-status";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";
  import {
    collectionAvailability,
    isCollectionBlocked as collectionAccessBlocked,
    isCollectionExportAvailable,
  } from "~/lib/collection-status";
  import { matchesRoutePrefix } from "~/lib/utils";

  const { t, locale } = useI18n();
  const commercialToast = useCommercialErrorToast();
  const username = computed(() => authCtx.user?.name || "User");

  const { openDialog } = useDialog();
  const confirm = useConfirm();

  const preferences = useViewPreferences();

  // get sidebar state from cookies
  const sidebarState = useCookie("sidebar:state", {
    readonly: true,
    decode: value => value !== "false",
  });
  const sidebarDefaultOpen = computed(() => sidebarState.value !== false);

  const { status, isCloud } = useAppStatus();

  // In hosted mode personal settings live in the cabinet. The sidebar shows
  // the signed-in email and links to the deployment-configured cabinet home.
  const accountLabel = computed(() => authCtx.user?.email ?? "");
  const cabinetHomeURL = computed(() => status.value?.cabinet?.homeUrl ?? "");

  const {
    selectedCollection,
    refreshStatuses,
    loaded: collectionsLoaded,
    ensureCollectionsReady,
    reset: resetCollections,
  } = useCollections();
  void ensureCollectionsReady().catch(() => undefined);

  const availability = computed(() => collectionAvailability(selectedCollection.value));
  const isCollectionBlocked = computed(() => collectionAccessBlocked(selectedCollection.value));
  const exportAvailable = computed(() => isCollectionExportAvailable(selectedCollection.value));
  const blockedNotice = computed(() => (availability.value.kind === "ready" ? null : availability.value));
  const blockedNoticeClass = computed(() =>
    blockedNotice.value?.kind === "forbidden"
      ? "border-destructive/40 bg-destructive/10"
      : "collection-notice-info border-sky-500/40 bg-sky-500/10"
  );

  // Only account, collection management, and export screens stay usable while
  // ordinary access is blocked. Everything else is unmounted, so stale data
  // cannot remain on screen after a deactivation.
  const restrictedRoutePrefixes = ["/profile", "/collection", "/no-collections"];
  const canRenderCollectionContent = computed(() => {
    if (!isCollectionBlocked.value) return true;
    return matchesRoutePrefix(route.path, restrictedRoutePrefixes);
  });

  const search = ref("");

  const triggerSearch = () => {
    if (search.value) {
      navigateTo({
        path: "/search",
        query: { q: search.value },
      });
      search.value = "";
      // remove focus from input
      if (document.activeElement && "blur" in document.activeElement) {
        (document.activeElement as HTMLElement).blur();
      }
    }
  };

  const openScanner = () => {
    // request permission
    if (navigator.mediaDevices) {
      navigator.mediaDevices
        .getUserMedia({ video: true })
        .then(() => {
          openDialog(DialogID.Scanner);
        })
        .catch(err => {
          console.error(err);
          toast.error(t("scanner.permission_denied"));
        });
    } else {
      toast.error(t("scanner.unsupported"));
    }
  };

  // Preload currency for screens that do not load collection metadata themselves.
  if (useRoute().path !== "/home") {
    void useFormatCurrency();
  }

  type DropdownItem = {
    id: number;
    name: ComputedRef<string>;
    shortcut: string;
    dialogId: DialogID;
  };

  const dropdown: DropdownItem[] = [
    {
      id: 0,
      name: computed(() => t("menu.create_item")),
      shortcut: "Shift+1",
      dialogId: DialogID.CreateEntity,
    },
    {
      id: 1,
      name: computed(() => t("menu.create_location")),
      shortcut: "Shift+2",
      dialogId: DialogID.CreateEntity,
    },
    {
      id: 2,
      name: computed(() => t("menu.create_tag")),
      shortcut: "Shift+3",
      dialogId: DialogID.CreateTag,
    },
  ];

  const route = useRoute();
  const router = useRouter();

  const nav: {
    icon: Component;
    active: ComputedRef<boolean>;
    id: number;
    name: ComputedRef<string>;
    to: string;
    collapsible?: {
      active: ComputedRef<boolean>;
      id: number;
      name: ComputedRef<string>;
      to: string;
    }[];
  }[] = [
    {
      icon: MdiHome,
      active: computed(() => route.path === "/home"),
      id: 0,
      name: computed(() => t("menu.home")),
      to: "/home",
    },
    {
      icon: MdiFileTree,
      id: 1,
      active: computed(() => route.path === "/locations"),
      name: computed(() => t("menu.locations")),
      to: "/locations",
    },
    {
      icon: MdiTagMultiple,
      id: 2,
      active: computed(() => route.path === "/tags"),
      name: computed(() => t("global.tags")),
      to: "/tags",
    },
    {
      icon: MdiMagnify,
      id: 3,
      active: computed(() => route.path === "/search"),
      name: computed(() => t("menu.search")),
      to: "/search",
    },
    {
      icon: MdiFileDocumentMultiple,
      id: 4,
      active: computed(() => route.path === "/templates"),
      name: computed(() => t("menu.templates")),
      to: "/templates",
    },
    {
      icon: MdiWrench,
      id: 5,
      active: computed(() => route.path === "/maintenance"),
      name: computed(() => t("menu.maintenance")),
      to: "/maintenance",
    },
    {
      icon: MdiCloudDownloadOutline,
      id: 8,
      active: computed(() => route.path === "/offline"),
      name: computed(() => t("offline.settings.nav")),
      to: "/offline",
    },
    {
      icon: MdiAccount,
      id: 6,
      active: computed(() => route.path === "/profile"),
      name: computed(() => t("menu.profile")),
      to: "/profile",
    },
    {
      icon: MdiCog,
      id: 7,
      active: computed(() => route.path.includes("/collection")),
      name: computed(() => t("menu.collection")),
      to: "/collection/members",
      collapsible: [
        {
          id: 61,
          active: computed(() => route.path === "/collection/members"),
          name: computed(() => t("collection.tabs.members")),
          to: "/collection/members",
        },
        {
          id: 62,
          active: computed(() => route.path === "/collection/invites"),
          name: computed(() => t("collection.tabs.invites")),
          to: "/collection/invites",
        },
        {
          id: 63,
          active: computed(() => route.path === "/collection/notifiers"),
          name: computed(() => t("collection.tabs.notifiers")),
          to: "/collection/notifiers",
        },
        {
          id: 64,
          active: computed(() => route.path === "/collection/settings"),
          name: computed(() => t("collection.tabs.settings")),
          to: "/collection/settings",
        },
        {
          id: 65,
          active: computed(() => route.path === "/collection/entity-types"),
          name: computed(() => t("collection.tabs.entity_types")),
          to: "/collection/entity-types",
        },
        {
          id: 66,
          active: computed(() => route.path === "/collection/tools"),
          name: computed(() => t("collection.tabs.tools")),
          to: "/collection/tools",
        },
      ],
    },
  ];

  // Third-party notifiers are disabled in the hosted pilot. Keep the rest of
  // the collection navigation, including member invitations and export.
  const visibleNav = computed(() => {
    if (!isCloud.value) return nav;

    return nav.map(item => ({
      ...item,
      collapsible: item.collapsible?.filter(child => child.to !== "/collection/notifiers"),
    }));
  });

  const mobileNav = computed(() => visibleNav.value.filter(item => !item.collapsible));

  const quickMenuActions = reactive([
    ...dropdown.map(v => ({
      text: computed(() => v.name.value),
      dialogId: v.dialogId,
      shortcut: v.shortcut.split("+")[1] as string,
      id: v.id,
      type: "create" as const,
    })),
    ...nav.map(v => ({
      text: computed(() => v.name.value),
      href: v.to,
      type: "navigate" as const,
    })),
  ]);

  const tagStore = useTagStore();
  void tagStore.ensureAllTagsFetched().catch(() => undefined);

  const locationStore = useLocationStore();
  void locationStore.ensureLocationsFetched().catch(() => undefined);
  void locationStore.ensureParentsFetched().catch(() => undefined);

  const entityTypeStore = useEntityTypeStore();
  void entityTypeStore.ensureFetched().catch(() => undefined);

  const api = useUserApi();

  onMounted(async () => {
    void locationStore.ensureParentsFetched().catch(() => undefined);
    void locationStore.refreshTree();

    startStatusPolling();

    // A hosted invitation must go through the browser-bound continuation and
    // the cabinet registration entry point, even when the recipient is
    // already signed in.
    const token = route.query.token;
    if (typeof token === "string" && token.length > 0) {
      const url = new URL(window.location.href);
      url.searchParams.delete("token");
      window.history.replaceState(history.state, "", url.toString());

      const { token: _, ...cleanQuery } = route.query;
      router.replace({ query: cleanQuery });

      if (isCloud.value) {
        window.location.assign(`/api/v1/groups/invitations/continue?token=${encodeURIComponent(token)}`);
        return;
      }

      openDialog(DialogID.JoinCollection, {
        params: { inviteCode: token },
      });
    }

    // An operator-prepared collection is not confirmed by opening the link or
    // signing in. Show an explicit confirmation action instead of the
    // automatic member-invitation acceptance below.
    const preparationID = route.query.preparation;
    if (typeof preparationID === "string" && preparationID.length > 0) {
      const url = new URL(window.location.href);
      url.searchParams.delete("preparation");
      window.history.replaceState(history.state, "", url.toString());
      const { preparation: _, ...cleanQuery } = route.query;
      router.replace({ query: cleanQuery });
      openDialog(DialogID.ConfirmPreparation, { params: { invitationId: preparationID } });
    }

    // The OIDC callback for an addressed invitation leaves it here for the
    // one-time acceptance. Doing it from the authenticated page means a
    // session revoked between the cabinet return and this call is denied by
    // the ordinary session checks.
    const invitationID = route.query.invitation;
    if (typeof invitationID === "string" && invitationID.length > 0) {
      const url = new URL(window.location.href);
      url.searchParams.delete("invitation");
      window.history.replaceState(history.state, "", url.toString());
      const { invitation: _, ...cleanQuery } = route.query;
      router.replace({ query: cleanQuery });

      const { error, status, data } = await api.group.acceptInvitationById(invitationID);
      if (error) {
        commercialToast(status, data, "components.collection.join_modal.toast.join_failed");
        return;
      }
      window.location.assign("/home");
    }

    // The callback could not bind the original invitation to this session.
    // Sign-in succeeded, but acceptance must be retried from the link.
    const invitationError = route.query.invitation_error;
    if (typeof invitationError === "string" && invitationError.length > 0) {
      const url = new URL(window.location.href);
      url.searchParams.delete("invitation_error");
      window.history.replaceState(history.state, "", url.toString());
      const { invitation_error: _, ...cleanQuery } = route.query;
      router.replace({ query: cleanQuery });
      toast.error(t("components.collection.join_modal.toast.join_failed"));
    }
  });

  onServerEvent(ServerEvent.TagMutation, () => {
    tagStore.refresh();
  });

  onServerEvent(ServerEvent.EntityMutation, () => {
    locationStore.refreshChildren();
    locationStore.refreshParents();
    locationStore.refreshTree();
  });

  const authCtx = useAuthContext();
  const offlineMode = useOfflineMode();
  const offlineReadOnly = computed(() => offlineMode.isReadOnly.value);
  const offlineOnlineOnlyBlocked = computed(() => isPreparedOfflineOnlineOnlyBlocked(offlineMode.state.value));
  const offlineUnavailable = computed(() => {
    if (offlineMode.unavailableCollectionId.value) {
      return true;
    }
    const state = offlineMode.state.value;
    if (!state || !state.saved) {
      return isBrowserOffline();
    }
    return !state.principalActive || !state.readAvailable;
  });
  // Local offline settings and cleanup stay reachable when no collection copy
  // is currently readable (including immediately after removing the copy).
  const offlineSettingsRoute = computed(() => route.path === "/offline");
  const collectionContentKey = computed(
    () => offlineMode.activeCollectionId.value ?? preferences.value.collectionId ?? "none"
  );
  const collectionContentReady = computed(
    () => collectionsLoaded.value || matchesRoutePrefix(route.path, collectionIndependentPaths)
  );

  watch(collectionContentKey, async (next, previous) => {
    if (!previous || previous === "none" || next === previous) {
      return;
    }
    tagStore.reset();
    locationStore.reset();
    entityTypeStore.types = null;
    await Promise.allSettled([
      tagStore.ensureAllTagsFetched(),
      locationStore.ensureLocationsFetched(),
      locationStore.ensureParentsFetched(),
      entityTypeStore.ensureFetched(),
      locationStore.refreshTree(),
    ]);
  });

  watch(
    () => authCtx.user?.id,
    userId => {
      if (userId && authCtx.user) {
        void offlineMode.initializeForUser(authCtx.user, preferences.value.collectionId ?? null);
      }
    },
    { immediate: true }
  );

  watch(
    () => preferences.value.collectionId,
    collectionId => {
      if (collectionId) {
        void offlineMode.setActiveCollection(collectionId);
      }
    }
  );

  watch(
    [offlineMode.isReadOnly, offlineOnlineOnlyBlocked, () => route.path],
    ([readOnly, onlineOnlyBlocked, path]) => {
      if (readOnly && isWriteOrAdminRoute(path)) {
        const target = readOnlyRedirectPath(path);
        if (target) {
          void navigateTo(target);
          return;
        }
      }
      if (onlineOnlyBlocked && isPreparedOfflineOnlineOnlyRoute(path)) {
        const target = preparedOfflineOnlineOnlyRedirectPath(path);
        if (target) {
          void navigateTo(target);
        }
      }
    },
    { immediate: true }
  );

  const STATUS_POLL_INTERVAL_MS = 10_000;
  let statusPollTimer: ReturnType<typeof setInterval> | undefined;
  let statusPollInFlight = false;

  async function refreshCollectionStatuses() {
    if (!isCloud.value || statusPollInFlight) return;
    if (typeof document !== "undefined" && document.visibilityState !== "visible") return;

    statusPollInFlight = true;
    try {
      await refreshStatuses();
    } finally {
      statusPollInFlight = false;
    }
  }

  function startStatusPolling() {
    if (!isCloud.value || statusPollTimer) return;

    statusPollTimer = setInterval(() => {
      void refreshCollectionStatuses();
    }, STATUS_POLL_INTERVAL_MS);
    void refreshCollectionStatuses();
  }

  function stopStatusPolling() {
    if (!statusPollTimer) return;
    clearInterval(statusPollTimer);
    statusPollTimer = undefined;
  }

  watch(isCloud, cloud => {
    if (cloud) {
      startStatusPolling();
    } else {
      stopStatusPolling();
    }
  });

  watch(
    () => selectedCollection.value?.commercialStatus,
    async (next, previous) => {
      if (!previous || !next || next === previous) return;

      if (next === "active") {
        // The blocked page was unmounted, so it mounts fresh when the slot
        // returns. Refresh the global stores that were populated before the
        // collection became inactive.
        await Promise.allSettled([
          tagStore.refresh(),
          locationStore.refreshChildren(),
          locationStore.refreshParents(),
          locationStore.refreshTree(),
          entityTypeStore.refresh(),
        ]);
      }
    }
  );

  watch(
    () => selectedCollection.value?.closure?.state,
    async (next, previous) => {
      if (!previous || !next || next === previous || next !== "cancelled") return;
      if (selectedCollection.value?.commercialStatus !== "active") return;

      // Cancelling a closure remounts ordinary collection content while the
      // commercial rights themselves did not change.
      await Promise.allSettled([
        tagStore.refresh(),
        locationStore.refreshChildren(),
        locationStore.refreshParents(),
        locationStore.refreshTree(),
        entityTypeStore.refresh(),
      ]);
    }
  );

  onUnmounted(() => {
    stopStatusPolling();
  });

  function openCollectionSettings() {
    void navigateTo("/collection/settings");
  }

  function openCollectionTools() {
    void navigateTo("/collection/tools");
  }

  async function logout() {
    const outstanding = await offlineMode.getUnsubmittedCount();
    if (outstanding > 0) {
      const result = await confirm.open({
        message: `${t("offline.confirm.sign_out_title")}\n\n${t("offline.confirm.sign_out", { count: outstanding })}`,
      });
      if (result.isCanceled) {
        return;
      }
    }
    await offlineMode.signOut();
    resetCollections();
    try {
      const result = await authCtx.logout(api);
      if (result?.error && authCtx.isAuthorized()) {
        authCtx.invalidateSession();
      }
    } catch {
      authCtx.invalidateSession();
    }
    navigateTo("/");
  }
</script>
