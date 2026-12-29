import { ref, computed } from "vue";
import { useAppStatus } from "~/composables/use-app-status";
import { usePublicApi, useUserApi } from "~/composables/use-api";
import { useViewPreferences } from "~/composables/use-preferences";
import { linkedCollectionId } from "~/lib/collection-link";
import { matchesRoutePrefix } from "~/lib/utils";
import type { CollectionClosure, CommercialStatus } from "~/lib/api/types/non-generated";
import { useOfflineMode } from "~/composables/use-offline-mode";
import { isBrowserOffline } from "~/lib/offline/guard";
import { useRoute, useRouter, navigateTo } from "#imports";

const COLLECTIONS_REQUEST_TIMEOUT_MS = 4_000;

async function withTimeout<T>(request: Promise<T>): Promise<T | "timeout"> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      request,
      new Promise<"timeout">(resolve => {
        timer = setTimeout(() => resolve("timeout"), COLLECTIONS_REQUEST_TIMEOUT_MS);
      }),
    ]);
  } finally {
    if (timer) {
      clearTimeout(timer);
    }
  }
}

export type CollectionSummary = {
  id: string;
  name: string;
  role?: string;
  commercialStatus?: CommercialStatus;
  closure?: CollectionClosure;
};

const collections = ref<CollectionSummary[]>([]);
const selectedId = ref<string | null>(null);
const refreshing = ref(false);
const statusRefreshing = ref(false);
const loaded = ref(false);
let loadPromise: Promise<void> | null = null;
let loadGeneration = 0;

// Account screens stay reachable without a collection. The hosted build offers
// its Corresponding Source on the profile page, so that page must not redirect
// to the empty-collection state.
export const collectionIndependentPaths = ["/no-collections", "/profile", "/offline"];

export const useCollections = () => {
  const applyOfflineCollections = async (
    prefs: ReturnType<typeof useViewPreferences>,
    options: { fallbackToSaved?: boolean } = {}
  ): Promise<boolean> => {
    try {
      const offline = useOfflineMode();
      const client = offline.getClient();
      const savedIds = client ? await client.listSavedCollectionIds().catch(() => []) : [];
      const saved: CollectionSummary[] = [];
      if (client) {
        for (const id of savedIds) {
          const snapshot = await client.getVisibleSnapshot(id).catch(() => null);
          if (snapshot) {
            saved.push({ id, name: snapshot.collection.name });
          }
        }
      }
      if (saved.length === 0) {
        return false;
      }
      const preferred = prefs.value.collectionId ?? null;
      const preferredSaved = preferred !== null && saved.some(collection => collection.id === preferred);
      if (preferred && !preferredSaved && !options.fallbackToSaved) {
        // While online, a selected collection without an offline copy belongs
        // to the network list. Show the saved copies only after the network
        // fails so switching to that collection is not reverted to a copy.
        return false;
      }
      collections.value = saved;
      if (preferred && preferredSaved) {
        selectedId.value = preferred;
      } else {
        selectedId.value = saved[0]!.id;
        if (!preferred) {
          prefs.value.collectionId = selectedId.value;
        }
      }
      if (selectedId.value) {
        await offline.setActiveCollection(selectedId.value);
      }
      return true;
    } catch (offlineError) {
      console.error("[useCollections] Offline collections fallback failed:", offlineError);
      return false;
    }
  };

  const loadFromNetwork = async (prefs: ReturnType<typeof useViewPreferences>): Promise<void> => {
    const api = useUserApi();

    console.debug("[useCollections] Fetching current user");
    const userResult = await withTimeout(api.user.self());
    if (userResult === "timeout") {
      throw new Error("current user request timed out");
    }
    const { data: userResp, error: userError } = userResult;
    const user = userResp?.item;
    if (userError || !user) {
      throw new Error("current user is unavailable");
    }
    console.debug("[useCollections] User loaded", { userId: user?.id, defaultGroupId: user?.defaultGroupId });

    console.debug("[useCollections] Fetching all groups");
    const groupsResult = await withTimeout(api.group.getAll());
    if (groupsResult === "timeout") {
      throw new Error("collections request timed out");
    }
    const { data: allGroups, error: groupsError } = groupsResult;
    if (groupsError || !Array.isArray(allGroups)) {
      throw new Error("collections are unavailable");
    }
    const available = Array.isArray(allGroups)
      ? allGroups.map(g => ({
          id: g.id,
          name: g.name,
          role: g.role,
          commercialStatus: g.commercialStatus,
          closure: g.closure,
        }))
      : [];

    collections.value = available;
    console.debug("[useCollections] Collections loaded", {
      count: collections.value.length,
      collections: collections.value,
    });

    try {
      const route = useRoute();
      if (collections.value.length === 0) {
        console.warn("[useCollections] No collections available for user");
        if (import.meta.client && route.path !== "/" && !matchesRoutePrefix(route.path, collectionIndependentPaths)) {
          console.log("[useCollections] Navigating to /no-collections (no available collections)");
          void navigateTo("/no-collections");
        }
      }
    } catch (e) {
      console.error("[useCollections] Navigation error:", e);
    }

    const prefId = prefs.value.collectionId ?? null;
    console.debug("[useCollections] Selection preference:", { prefId });

    // An email or shared link may name the collection it should open. It
    // wins over the previously selected collection and is consumed so a
    // later manual switch is not pulled back on reload.
    let selectedFromLink = false;
    try {
      const route = useRoute();
      let isHosted = useAppStatus().isCloud.value;
      if (!isHosted && linkedCollectionId(route.query)) {
        const { data: status } = await usePublicApi().status();
        isHosted = status?.cloud === true;
      }
      const requestedCollectionId = isHosted ? linkedCollectionId(route.query) : null;
      if (requestedCollectionId && collections.value.find(c => c.id === requestedCollectionId)) {
        selectedId.value = requestedCollectionId;
        prefs.value.collectionId = requestedCollectionId;
        selectedFromLink = true;
        const { collection: _requestedCollection, ...rest } = route.query;
        void useRouter().replace({ path: route.path, query: rest, hash: route.hash });
        console.debug("[useCollections] Using linked collection", { selectedId: requestedCollectionId });
      }
    } catch (e) {
      console.error("[useCollections] Requested collection handling error:", e);
    }

    if (!selectedFromLink) {
      if (prefId && collections.value.find(c => c.id === prefId)) {
        selectedId.value = prefId;
        console.debug("[useCollections] Using preferred collection", { selectedId: prefId });
      } else if (user?.defaultGroupId && collections.value.find(c => c.id === user.defaultGroupId)) {
        selectedId.value = user.defaultGroupId;
        prefs.value.collectionId = selectedId.value;
        console.debug("[useCollections] Using user default collection", { selectedId: user.defaultGroupId });
      } else if (collections.value.length > 0) {
        const first = collections.value[0];
        if (first) {
          selectedId.value = first.id;
          prefs.value.collectionId = selectedId.value;
          console.debug("[useCollections] Using first available collection", { selectedId: first.id });
        }
      } else {
        selectedId.value = null;
        prefs.value.collectionId = null;
        console.warn("[useCollections] No collection selected - empty list");
      }
    }
  };

  const runLoad = async (generation: number) => {
    refreshing.value = true;
    console.debug("[useCollections] Starting load");

    try {
      const prefs = useViewPreferences();
      if (import.meta.client && isBrowserOffline()) {
        await applyOfflineCollections(prefs, { fallbackToSaved: true });
        return;
      }

      // Open saved collections immediately; iOS can report navigator.onLine
      // true even with no network, so waiting for the REST requests would
      // delay the collection selector and home data by several seconds.
      if (import.meta.client && (await applyOfflineCollections(prefs))) {
        void loadFromNetwork(prefs).catch(async e => {
          console.error("[useCollections] Error loading collections:", e);
          await applyOfflineCollections(prefs, { fallbackToSaved: true });
        });
        return;
      }

      await loadFromNetwork(prefs);
    } catch (e) {
      console.error("[useCollections] Error loading collections:", e);
      await applyOfflineCollections(useViewPreferences(), { fallbackToSaved: true });
    } finally {
      if (generation === loadGeneration) {
        refreshing.value = false;
        loaded.value = true;
        console.debug("[useCollections] Load complete", { selectedId: selectedId.value });
      }
    }
  };

  const load = async () => {
    if (window.location.pathname === "/") {
      console.debug("[useCollections] On root path '/', skipping load");
      return;
    }

    if (loadPromise) {
      console.debug("[useCollections] Load already in progress, awaiting");
      return loadPromise;
    }

    const generation = loadGeneration;
    loadPromise = runLoad(generation).finally(() => {
      if (generation === loadGeneration) {
        loadPromise = null;
      }
    });
    return loadPromise;
  };

  /**
   * Wait for the collection selection to be restored (from saved copies or
   * the network) before issuing collection-scoped reads. Sharing this promise
   * keeps the layout and pages from racing on two loads or rendering with an
   * unresolved collection key.
   */
  const ensureCollectionsReady = async () => {
    if (loaded.value) {
      return;
    }
    await load();
  };

  const reset = () => {
    loadGeneration += 1;
    loadPromise = null;
    collections.value = [];
    selectedId.value = null;
    refreshing.value = false;
    statusRefreshing.value = false;
    loaded.value = false;
  };

  const set = (id: string | null) => {
    selectedId.value = id;
    try {
      const prefs = useViewPreferences();
      prefs.value.collectionId = id;
    } catch (e) {
      // ignore
    }
  };

  const clear = () => {
    set(null);
  };

  /**
   * Refresh only the commercial status of the collections already known to
   * the app. This is deliberately cheap enough to poll: it never changes the
   * selected collection or resets the current page.
   */
  const refreshStatuses = async () => {
    if (statusRefreshing.value) return;

    statusRefreshing.value = true;
    try {
      const api = useUserApi();
      const { data, error } = await api.group.getAll();
      if (error || !Array.isArray(data)) return;

      const statusById = new Map(data.map(g => [g.id, g.commercialStatus]));
      const closureById = new Map(data.map(g => [g.id, g.closure]));
      collections.value = collections.value.map(collection => ({
        ...collection,
        commercialStatus: statusById.get(collection.id) ?? collection.commercialStatus,
        closure: closureById.get(collection.id) ?? collection.closure,
      }));
    } catch {
      // Status polling is best-effort; a transient failure must not disturb
      // the currently selected collection or show an error dialog.
    } finally {
      statusRefreshing.value = false;
    }
  };

  const selectedCollection = computed(() => collections.value.find(c => c.id === selectedId.value) ?? null);

  return {
    collections,
    selectedId,
    selectedCollection,
    refreshing,
    statusRefreshing,
    loaded,
    load,
    ensureCollectionsReady,
    reset,
    refreshStatuses,
    set,
    clear,
  };
};
