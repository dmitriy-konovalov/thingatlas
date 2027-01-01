export type EntityTabId = "details" | "maintenance" | "edit" | "history";

export interface EntityTab {
  id: EntityTabId;
  labelKey: string;
  to: string;
}

export function itemTabs(itemId: string, readOnly: boolean): EntityTab[] {
  const tabs: EntityTab[] = [
    { id: "details", labelKey: "items.details", to: `/item/${itemId}` },
    { id: "maintenance", labelKey: "global.maintenance", to: `/item/${itemId}/maintenance` },
  ];

  if (!readOnly) {
    tabs.push({ id: "edit", labelKey: "global.edit", to: `/item/${itemId}/edit` });
  }

  tabs.push({ id: "history", labelKey: "history.tab", to: `/item/${itemId}/history` });
  return tabs;
}

export function locationTabs(locationId: string): EntityTab[] {
  return [
    { id: "details", labelKey: "items.details", to: `/location/${locationId}` },
    { id: "history", labelKey: "history.tab", to: `/location/${locationId}/history` },
  ];
}

export function normalizeEntityTabPath(path: string): string {
  const withoutQuery = path.replace(/[?#].*$/, "");
  if (withoutQuery.length > 1) {
    return withoutQuery.replace(/\/+$/, "");
  }
  return withoutQuery;
}

export function isEntityTabActive(currentPath: string, tabPath: string): boolean {
  return normalizeEntityTabPath(currentPath) === normalizeEntityTabPath(tabPath);
}
