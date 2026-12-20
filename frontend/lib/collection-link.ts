const collectionIdPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Return the valid collection UUID named by an internal link query, if any.
 * Links such as the maintenance reminder email carry only this identifier.
 */
export function linkedCollectionId(query: Record<string, unknown> | undefined): string | null {
  const raw = query?.collection;
  return typeof raw === "string" && collectionIdPattern.test(raw) ? raw : null;
}
