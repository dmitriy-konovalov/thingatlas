<script setup lang="ts">
  import { Button } from "@/components/ui/button";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { useAppStatus } from "~/composables/use-app-status";

  definePageMeta({
    middleware: ["auth"],
  });

  const { openDialog } = useDialog();
  const { status, isCloud } = useAppStatus();
  const { usage, loading: usageLoading, failed: usageFailed, load: loadUsage } = useCommercialUsage(isCloud);

  const cabinetHomeURL = computed(() => status.value?.cabinet?.homeUrl ?? "");

  const collectionPlaces = computed(() => usage.value?.collectionPlaces ?? null);
  const hasActivePlaceLimit = computed(
    () => usage.value?.limitsActive === true && collectionPlaces.value?.limit != null
  );
  const placesUsed = computed(() => collectionPlaces.value?.used ?? 0);
  const placesLimit = computed(() => collectionPlaces.value?.limit ?? 0);
  const placesAvailable = computed(() => Math.max(placesLimit.value - placesUsed.value, 0));
  const placesExhausted = computed(() => hasActivePlaceLimit.value && placesAvailable.value === 0);
</script>

<template>
  <BaseContainer class="flex justify-center">
    <div class="w-full">
      <BaseCard>
        <template #title>
          <h2 class="text-center text-xl font-semibold tracking-tight">
            {{ $t("collection.no_collections.title") }}
          </h2>
        </template>

        <div class="mx-4 mb-4 flex flex-col gap-4 text-sm text-muted-foreground">
          <p v-if="status" class="text-center text-base text-foreground">
            {{ $t(isCloud ? "collection.no_collections.hosted_empty" : "collection.no_collections.message") }}
          </p>

          <template v-if="isCloud">
            <p v-if="usageLoading" class="text-center" data-testid="no-collections-places-loading">
              {{ $t("collection.no_collections.places_loading") }}
            </p>

            <div
              v-else-if="placesExhausted"
              class="flex flex-col gap-2 rounded-md border p-3 text-center"
              data-testid="no-collections-places-exhausted"
            >
              <p class="font-medium text-foreground">
                {{
                  $t("collection.no_collections.places_exhausted", {
                    used: placesUsed,
                    limit: placesLimit,
                  })
                }}
              </p>
              <p>
                {{
                  $t(
                    cabinetHomeURL
                      ? "collection.no_collections.places_exhausted_cabinet"
                      : "collection.no_collections.places_exhausted_operator"
                  )
                }}
              </p>
              <Button v-if="cabinetHomeURL" as-child variant="secondary" size="sm" class="mx-auto">
                <a :href="cabinetHomeURL" data-testid="no-collections-cabinet-link">
                  {{ $t("collection.no_collections.open_cabinet") }}
                </a>
              </Button>
            </div>

            <p v-else-if="hasActivePlaceLimit" class="text-center" data-testid="no-collections-places-available">
              {{
                $t("collection.no_collections.places_available", {
                  used: placesUsed,
                  limit: placesLimit,
                  available: placesAvailable,
                })
              }}
            </p>

            <p v-else-if="usageFailed" class="text-center" data-testid="no-collections-places-unknown">
              {{ $t("collection.no_collections.places_unknown") }}
              <Button variant="link" size="sm" class="h-auto p-0 text-sm underline" @click="loadUsage">
                {{ $t("collection.no_collections.places_retry") }}
              </Button>
            </p>
          </template>

          <div v-if="status" class="flex flex-col gap-2 sm:flex-row sm:justify-center">
            <Button
              class="w-full sm:w-auto"
              :disabled="placesExhausted"
              @click="
                openDialog(DialogID.CreateCollection, {
                  params: {
                    redirectTo: '/home',
                  },
                })
              "
            >
              {{ $t("collection.no_collections.create") }}
            </Button>
            <Button
              v-if="!isCloud"
              class="w-full sm:w-auto"
              variant="secondary"
              @click="
                openDialog(DialogID.JoinCollection, {
                  params: {
                    redirectTo: '/home',
                  },
                })
              "
            >
              {{ $t("collection.no_collections.join") }}
            </Button>
          </div>
        </div>
      </BaseCard>
    </div>
  </BaseContainer>
</template>
