import type { EntityTypeSummary } from "./api/types/data-contracts";

export function defaultEntityTypeIds(
  types: readonly Pick<EntityTypeSummary, "id" | "isLocation" | "createdAt">[]
): Set<string> {
  // The API does not expose a system flag. Mirror its oldest-type lookup for each category.
  const oldestFirst = [...types].sort(
    (left, right) =>
      new Date(left.createdAt).getTime() - new Date(right.createdAt).getTime() || left.id.localeCompare(right.id)
  );
  return new Set(
    [oldestFirst.find(type => !type.isLocation), oldestFirst.find(type => type.isLocation)].flatMap(type =>
      type ? [type.id] : []
    )
  );
}

const SYSTEM_ITEM_NAMES = new Set(["Item", "global.item"]);
const SYSTEM_LOCATION_NAMES = new Set(["Location", "global.location"]);

export function entityTypeName(
  type: Pick<EntityTypeSummary, "id" | "name" | "isLocation">,
  defaultIds: ReadonlySet<string>,
  translate: (key: "global.item" | "global.location") => string
): string {
  if (!defaultIds.has(type.id)) return type.name;
  // HomeBox v0.27.1 archives and legacy merged collections store system types
  // under their translation keys, while newer collections store Item/Location.
  if (type.isLocation && SYSTEM_LOCATION_NAMES.has(type.name)) return translate("global.location");
  if (!type.isLocation && SYSTEM_ITEM_NAMES.has(type.name)) return translate("global.item");
  return type.name;
}
