import type { EntitySummary } from "~~/lib/api/types/data-contracts";

export function itemsTable(snapshot: { recentItems: EntitySummary[] }) {
  return {
    items: snapshot.recentItems,
  };
}
