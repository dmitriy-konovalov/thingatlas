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

export function entityTypeName(
  type: Pick<EntityTypeSummary, "id" | "name" | "isLocation">,
  defaultIds: ReadonlySet<string>,
  translate: (key: "global.item" | "global.location") => string
): string {
  if (!defaultIds.has(type.id)) return type.name;
  if (type.isLocation && type.name === "Location") return translate("global.location");
  if (!type.isLocation && type.name === "Item") return translate("global.item");
  return type.name;
}
