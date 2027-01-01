import type { OfflineSnapshotEntity, OfflineSnapshotEntityType, OfflineSnapshotTag, OfflineSnapshotV1 } from "./types";

/**
 * Local, database-equivalent query semantics for offline collection copies.
 *
 * This mirrors backend/internal/data/repo/repo_entity_selector.go,
 * repo_entities.go and internal/data/search/{database,tokenize}.go. Keep these
 * rules aligned with the server when search or filters change.
 */

const MAX_TOKENS = 8;
export const MAX_ANCESTOR_DEPTH = 64;
const MAX_TREE_LEVEL = 10;
const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export class OfflineQueryError extends Error {
  readonly status: number;

  constructor(message: string, status = 422) {
    super(message);
    this.name = "OfflineQueryError";
    this.status = status;
  }
}

export interface OfflineFieldFilter {
  name: string;
  value: string;
}

/** Existing items query shape plus the server query options the screens do not expose yet. */
export interface OfflineItemQuery {
  q?: string;
  page?: number;
  pageSize?: number;
  tags?: string[];
  matchAllTags?: boolean;
  negateTags?: boolean;
  parentIds?: string[];
  locationIds?: string[];
  directParentIds?: string[];
  locationSubtreeIds?: string[];
  parentItemIds?: string[];
  entityTypeIds?: string[];
  fields?: Array<string | OfflineFieldFilter>;
  includeArchived?: boolean;
  archiveMode?: string;
  orderBy?: string;
  orderDirection?: string;
  onlyWithoutPhoto?: boolean;
  onlyWithPhoto?: boolean;
  isLocation?: boolean | null;
  filterChildren?: boolean;
}

export interface OfflineQueryResult {
  entities: OfflineSnapshotEntity[];
  total: number;
  page: number;
  pageSize: number;
}

export interface OfflineQueryPlan {
  search: string;
  searchTokens: string[];
  assetId: number;
  archiveMode: "active" | "archived" | "all";
  page: number;
  pageSize: number;
  entityTypeIds: string[];
  parentIds: string[];
  directParentIds: string[];
  locationSubtreeIds: string[];
  parentItemIds: string[];
  tagIds: string[];
  fields: OfflineFieldFilter[];
  matchAllTags: boolean;
  negateTags: boolean;
  onlyWithoutPhoto: boolean;
  onlyWithPhoto: boolean;
  isLocation: boolean | null;
  filterChildren: boolean;
  orderBy: string;
  orderDirection: string;
}

function filterValidIds(ids: string[] | undefined): string[] {
  if (!Array.isArray(ids)) {
    return [];
  }
  return ids.filter(id => typeof id === "string" && UUID_PATTERN.test(id));
}

function normalizeFields(fields: OfflineItemQuery["fields"]): OfflineFieldFilter[] {
  if (!Array.isArray(fields)) {
    return [];
  }
  const result: OfflineFieldFilter[] = [];
  for (const raw of fields) {
    if (typeof raw === "string") {
      const index = raw.indexOf("=");
      if (index === -1) {
        continue;
      }
      result.push({ name: raw.slice(0, index), value: raw.slice(index + 1) });
    } else if (raw && typeof raw.name === "string" && typeof raw.value === "string") {
      result.push({ name: raw.name, value: raw.value });
    }
  }
  return result;
}

function normalizePage(value: number | undefined): number {
  if (typeof value !== "number" || !Number.isInteger(value)) {
    return -1;
  }
  return value;
}

/**
 * Mirror strconv.Atoi after stripping quotes and dashes (repo.ParseAssetID).
 * Returns null when the input is not an integer.
 */
export function parseAssetIdString(raw: string): number | null {
  const cleaned = raw.replaceAll('"', "").replaceAll("-", "");
  if (!/^[+-]?\d+$/.test(cleaned)) {
    return null;
  }
  const parsed = Number.parseInt(cleaned, 10);
  if (!Number.isSafeInteger(parsed)) {
    return null;
  }
  return parsed;
}

/** Parse the formatted snapshot assetId ("000-042" or "") into the numeric database value. */
export function snapshotAssetIdNumber(assetId: string): number {
  const parsed = parseAssetIdString(assetId);
  return parsed === null ? 0 : parsed;
}

/**
 * Tokenize a free-text query exactly like internal/data/search.Tokenize:
 * whitespace splits, double quotes keep a phrase together, empty and duplicate
 * tokens are dropped, and at most eight tokens are kept.
 */
export function tokenizeSearchQuery(query: string): string[] {
  const tokens: string[] = [];
  const seen = new Set<string>();
  let current = "";
  let inQuotes = false;

  const flush = () => {
    const token = current;
    current = "";
    if (!token || seen.has(token)) {
      return;
    }
    seen.add(token);
    tokens.push(token);
  };

  for (const rune of Array.from(query)) {
    if (rune === '"') {
      if (inQuotes) {
        flush();
      }
      inQuotes = !inQuotes;
    } else if (!inQuotes && /\s/u.test(rune)) {
      flush();
    } else {
      current += rune;
    }
  }
  flush();

  return tokens.slice(0, MAX_TOKENS);
}

function removeDiacritics(text: string): string {
  return text.normalize("NFD").replace(/\p{M}/gu, "").normalize("NFC");
}

function unicodeCaseFold(text: string): string {
  // toUpperCase expands ß→SS and ligatures; lowering afterwards gives JS the
  // closest equivalent of Go's cases.Fold, and final sigma folds to medial sigma.
  return text.toUpperCase().toLowerCase().replaceAll("\u03c2", "\u03c3");
}

/** textutils.Fold: accent removal, Unicode case folding, accent removal again. */
export function foldSearchText(text: string): string {
  return removeDiacritics(unicodeCaseFold(removeDiacritics(text)));
}

function normalizeArchiveMode(archiveMode: string, includeArchived: boolean): "active" | "archived" | "all" {
  const mode = archiveMode.trim();
  if (!mode) {
    return includeArchived ? "all" : "active";
  }
  if (mode !== "active" && mode !== "archived" && mode !== "all") {
    throw new OfflineQueryError("archiveMode must be active, archived or all");
  }
  if (includeArchived && mode !== "all") {
    throw new OfflineQueryError("archiveMode conflicts with includeArchived");
  }
  return mode;
}

/** Parse controller-level query parameters into the repository query plan. */
export function buildOfflineQueryPlan(query: OfflineItemQuery = {}): OfflineQueryPlan {
  const rawSearch = typeof query.q === "string" ? query.q : "";
  let search = rawSearch;
  let assetId = 0;

  if (rawSearch.startsWith("#")) {
    const parsed = parseAssetIdString(rawSearch.slice(1));
    if (parsed !== null) {
      search = "";
      assetId = parsed;
    }
  }

  return {
    search,
    searchTokens: tokenizeSearchQuery(search),
    assetId,
    archiveMode: normalizeArchiveMode(query.archiveMode ?? "", Boolean(query.includeArchived)),
    page: normalizePage(query.page),
    pageSize: normalizePage(query.pageSize),
    entityTypeIds: filterValidIds(query.entityTypeIds),
    parentIds: [...filterValidIds(query.parentIds), ...filterValidIds(query.locationIds)],
    directParentIds: filterValidIds(query.directParentIds),
    locationSubtreeIds: filterValidIds(query.locationSubtreeIds),
    parentItemIds: filterValidIds(query.parentItemIds),
    tagIds: filterValidIds(query.tags),
    fields: normalizeFields(query.fields),
    matchAllTags: Boolean(query.matchAllTags),
    negateTags: Boolean(query.negateTags),
    onlyWithoutPhoto: Boolean(query.onlyWithoutPhoto),
    onlyWithPhoto: Boolean(query.onlyWithPhoto),
    isLocation: query.isLocation ?? null,
    filterChildren: Boolean(query.filterChildren),
    orderBy: typeof query.orderBy === "string" ? query.orderBy : "",
    orderDirection: typeof query.orderDirection === "string" ? query.orderDirection : "",
  };
}

export function hasId(value: string | null | undefined): value is string {
  return typeof value === "string" && value.length > 0;
}

export function compareStrings(left: string, right: string): number {
  return left < right ? -1 : left > right ? 1 : 0;
}

function compareNumbers(left: number, right: number): number {
  return left < right ? -1 : left > right ? 1 : 0;
}

function lowerText(text: string): string {
  return text.toLowerCase();
}

/**
 * Normalize an RFC 3339 timestamp to a fixed-width UTC string so fractional
 * seconds (including sub-millisecond database values) sort chronologically.
 */
function sortableTimestamp(value: string): string {
  const match = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/.exec(value);
  if (!match) {
    return value;
  }
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) {
    return value;
  }
  const utc = new Date(parsed);
  const fraction = (match[2] ?? "").padEnd(9, "0").slice(0, 9);
  return `${utc.toISOString().slice(0, 19)}.${fraction}Z`;
}

export class OfflineSearchIndex {
  readonly snapshot: OfflineSnapshotV1;
  private readonly entityById: Map<string, OfflineSnapshotEntity>;
  private readonly tagById: Map<string, OfflineSnapshotTag>;
  private readonly typeById: Map<string, OfflineSnapshotEntityType>;
  private readonly searchSurfaces = new Map<string, string[]>();
  private readonly childrenByParent = new Map<string, OfflineSnapshotEntity[]>();
  private readonly tagChildren = new Map<string, OfflineSnapshotTag[]>();

  constructor(snapshot: OfflineSnapshotV1) {
    this.snapshot = snapshot;
    this.entityById = new Map(snapshot.entities.map(entity => [entity.id, entity]));
    this.tagById = new Map(snapshot.tags.map(tag => [tag.id, tag]));
    this.typeById = new Map(snapshot.entityTypes.map(type => [type.id, type]));
    for (const entity of snapshot.entities) {
      if (hasId(entity.parentId)) {
        const siblings = this.childrenByParent.get(entity.parentId) ?? [];
        siblings.push(entity);
        this.childrenByParent.set(entity.parentId, siblings);
      }
    }
    for (const tag of snapshot.tags) {
      if (hasId(tag.parentId)) {
        const children = this.tagChildren.get(tag.parentId) ?? [];
        children.push(tag);
        this.tagChildren.set(tag.parentId, children);
      }
    }
  }

  getEntity(id: string): OfflineSnapshotEntity | null {
    return this.entityById.get(id) ?? null;
  }

  getTag(id: string): OfflineSnapshotTag | null {
    return this.tagById.get(id) ?? null;
  }

  getEntityType(id: string | null | undefined): OfflineSnapshotEntityType | null {
    if (!hasId(id)) {
      return null;
    }
    return this.typeById.get(id) ?? null;
  }

  isLocationEntity(entity: OfflineSnapshotEntity): boolean {
    return this.getEntityType(entity.entityTypeId)?.isLocation === true;
  }

  childrenOf(entityId: string): OfflineSnapshotEntity[] {
    return this.childrenByParent.get(entityId) ?? [];
  }

  directChildTags(tagId: string): OfflineSnapshotTag[] {
    return this.tagChildren.get(tagId) ?? [];
  }

  private surfacesFor(entity: OfflineSnapshotEntity): string[] {
    const cached = this.searchSurfaces.get(entity.id);
    if (cached) {
      return cached;
    }
    const rawValues = [
      entity.name,
      entity.description,
      entity.serialNumber,
      entity.modelNumber,
      entity.manufacturer,
      entity.notes,
      entity.purchaseFrom,
    ];
    for (const tagId of entity.tagIds) {
      const tag = this.tagById.get(tagId);
      if (tag) {
        rawValues.push(tag.name);
      }
    }
    for (const field of entity.fields) {
      rawValues.push(field.textValue);
    }
    const folded = rawValues.map(foldSearchText);
    this.searchSurfaces.set(entity.id, folded);
    return folded;
  }

  private matchesSearch(entity: OfflineSnapshotEntity, tokens: string[]): boolean {
    if (tokens.length === 0) {
      return true;
    }
    const surfaces = this.surfacesFor(entity);
    for (const token of tokens) {
      const folded = foldSearchText(token);
      if (!surfaces.some(surface => surface.includes(folded))) {
        return false;
      }
    }
    return true;
  }

  private expandTagDescendants(ids: string[]): Set<string> {
    const result = new Set(ids);
    const queue = [...ids];
    while (queue.length > 0) {
      const current = queue.shift()!;
      for (const child of this.tagChildren.get(current) ?? []) {
        if (!result.has(child.id)) {
          result.add(child.id);
          queue.push(child.id);
        }
      }
    }
    return result;
  }

  private expandLocationSubtree(ids: string[]): Set<string> {
    const result = new Set(ids);
    let frontier = [...ids];
    for (let depth = 0; depth < MAX_ANCESTOR_DEPTH && frontier.length > 0; depth += 1) {
      const next: string[] = [];
      const frontierSet = new Set(frontier);
      for (const entity of this.snapshot.entities) {
        if (!hasId(entity.parentId) || !frontierSet.has(entity.parentId) || !this.isLocationEntity(entity)) {
          continue;
        }
        if (result.has(entity.id)) {
          continue;
        }
        result.add(entity.id);
        next.push(entity.id);
      }
      frontier = next;
    }
    return result;
  }

  private matchesTags(entity: OfflineSnapshotEntity, plan: OfflineQueryPlan): boolean {
    if (plan.tagIds.length === 0) {
      return true;
    }
    const entityTags = new Set(entity.tagIds);
    if (plan.negateTags) {
      const descendants = this.expandTagDescendants(plan.tagIds);
      return ![...descendants].some(tagId => entityTags.has(tagId));
    }
    if (plan.matchAllTags) {
      return plan.tagIds.every(tagId => {
        const descendants = this.expandTagDescendants([tagId]);
        return [...descendants].some(candidate => entityTags.has(candidate));
      });
    }
    const descendants = this.expandTagDescendants(plan.tagIds);
    return [...descendants].some(tagId => entityTags.has(tagId));
  }

  private hasPrimaryPhoto(entity: OfflineSnapshotEntity): boolean {
    return entity.attachments.some(attachment => attachment.primary && attachment.type === "photo");
  }

  private effectiveLocationId(entity: OfflineSnapshotEntity): string | null {
    if (hasId(entity.locationId)) {
      return entity.locationId;
    }
    return hasId(entity.parentId) ? entity.parentId : null;
  }

  private matchesEffectiveLocation(entity: OfflineSnapshotEntity, ids: Set<string>): boolean {
    if (hasId(entity.locationId)) {
      return ids.has(entity.locationId);
    }
    return hasId(entity.parentId) && ids.has(entity.parentId);
  }

  private matchesType(entity: OfflineSnapshotEntity, plan: OfflineQueryPlan): boolean {
    if (plan.entityTypeIds.length > 0) {
      return hasId(entity.entityTypeId) && plan.entityTypeIds.includes(entity.entityTypeId);
    }
    if (plan.isLocation === true) {
      return this.isLocationEntity(entity);
    }
    // Default (nil or false): items only, including entities without a type.
    const type = this.getEntityType(entity.entityTypeId);
    return type === null || !type.isLocation;
  }

  private nearestLocation(entity: OfflineSnapshotEntity): OfflineSnapshotEntity | null {
    let current = hasId(entity.parentId) ? this.entityById.get(entity.parentId) : undefined;
    for (let depth = 0; current && depth < MAX_ANCESTOR_DEPTH; depth += 1) {
      if (this.isLocationEntity(current)) {
        return current;
      }
      current = hasId(current.parentId) ? this.entityById.get(current.parentId) : undefined;
    }
    return null;
  }

  private comparator(plan: OfflineQueryPlan): (left: OfflineSnapshotEntity, right: OfflineSnapshotEntity) => number {
    const orderBy = plan.orderBy;
    const direction = plan.orderDirection;
    if (orderBy === "location") {
      const desc = direction === "desc";
      const cache = new Map<string, { location: string | null; name: string }>();
      const values = (entity: OfflineSnapshotEntity) => {
        let cached = cache.get(entity.id);
        if (!cached) {
          const location = this.nearestLocation(entity);
          cached = {
            location: location ? lowerText(location.name) : null,
            name: lowerText(entity.name),
          };
          cache.set(entity.id, cached);
        }
        return cached;
      };
      return (left, right) => {
        const a = values(left);
        const b = values(right);
        if (a.location === null && b.location === null) {
          return compareStrings(a.name, b.name);
        }
        if (a.location === null) {
          return 1;
        }
        if (b.location === null) {
          return -1;
        }
        const locationComparison = compareStrings(a.location, b.location);
        if (locationComparison !== 0) {
          return desc ? -locationComparison : locationComparison;
        }
        return compareStrings(a.name, b.name);
      };
    }

    const normalizedOrder = [
      "createdAt",
      "updatedAt",
      "assetId",
      "quantity",
      "insured",
      "archived",
      "purchasePrice",
    ].includes(orderBy)
      ? orderBy
      : "name";
    const defaultDesc = normalizedOrder === "createdAt" || normalizedOrder === "updatedAt";
    const desc = direction === "desc" || (direction === "" && defaultDesc);

    const valueOf = (entity: OfflineSnapshotEntity): string | number => {
      switch (normalizedOrder) {
        case "createdAt":
          return sortableTimestamp(entity.createdAt);
        case "updatedAt":
          return sortableTimestamp(entity.updatedAt);
        case "assetId":
          return snapshotAssetIdNumber(entity.assetId);
        case "quantity":
          return entity.quantity;
        case "insured":
          return entity.insured ? 1 : 0;
        case "archived":
          return entity.archived ? 1 : 0;
        case "purchasePrice":
          return entity.purchasePrice;
        default:
          return entity.name;
      }
    };

    return (left, right) => {
      const a = valueOf(left);
      const b = valueOf(right);
      const comparison =
        typeof a === "number" && typeof b === "number" ? compareNumbers(a, b) : compareStrings(String(a), String(b));
      return desc ? -comparison : comparison;
    };
  }

  query(rawQuery: OfflineItemQuery = {}): OfflineQueryResult {
    const plan = buildOfflineQueryPlan(rawQuery);
    const parentIdSet = new Set(plan.parentIds);
    const directParentIdSet = new Set(plan.directParentIds);
    const subtreeIds = new Set<string>(plan.locationSubtreeIds);
    if (plan.locationSubtreeIds.length > 0) {
      for (const id of this.expandLocationSubtree(plan.locationSubtreeIds)) {
        subtreeIds.add(id);
      }
    }
    const parentItemIdSet = new Set(plan.parentItemIds);

    let entities = this.snapshot.entities.filter(entity => {
      if (!this.matchesType(entity, plan)) {
        return false;
      }
      if (plan.archiveMode === "active" && entity.archived) {
        return false;
      }
      if (plan.archiveMode === "archived" && !entity.archived) {
        return false;
      }
      if (plan.assetId > 0 && snapshotAssetIdNumber(entity.assetId) !== plan.assetId) {
        return false;
      }
      if (plan.search.trim() !== "" && !this.matchesSearch(entity, plan.searchTokens)) {
        return false;
      }
      if (plan.parentIds.length > 0 && !this.matchesEffectiveLocation(entity, parentIdSet)) {
        return false;
      }
      if (plan.directParentIds.length > 0 && !(hasId(entity.parentId) && directParentIdSet.has(entity.parentId))) {
        return false;
      }
      if (plan.locationSubtreeIds.length > 0 && !this.matchesEffectiveLocation(entity, subtreeIds)) {
        return false;
      }
      if (plan.parentItemIds.length > 0 && !(hasId(entity.parentId) && parentItemIdSet.has(entity.parentId))) {
        return false;
      }
      if (!this.matchesTags(entity, plan)) {
        return false;
      }
      if (plan.fields.length > 0) {
        const matches = plan.fields.some(filter =>
          entity.fields.some(field => field.name === filter.name && field.textValue === filter.value)
        );
        if (!matches) {
          return false;
        }
      }
      if (plan.onlyWithoutPhoto && this.hasPrimaryPhoto(entity)) {
        return false;
      }
      if (plan.onlyWithPhoto && !this.hasPrimaryPhoto(entity)) {
        return false;
      }
      if (plan.filterChildren && hasId(entity.parentId)) {
        return false;
      }
      return true;
    });

    const total = entities.length;
    entities = [...entities].sort(this.comparator(plan));

    if (plan.page !== -1 || plan.pageSize !== -1) {
      const offset = Math.max(0, (plan.page - 1) * plan.pageSize);
      if (plan.pageSize === -1) {
        entities = entities.slice(offset);
      } else {
        entities = entities.slice(offset, offset + Math.max(0, plan.pageSize));
      }
    }

    return {
      entities,
      total,
      page: plan.page,
      pageSize: plan.pageSize,
    };
  }
}

export function createOfflineSearchIndex(snapshot: OfflineSnapshotV1): OfflineSearchIndex {
  return new OfflineSearchIndex(snapshot);
}

export function queryOfflineEntities(snapshot: OfflineSnapshotV1, query: OfflineItemQuery = {}): OfflineQueryResult {
  return new OfflineSearchIndex(snapshot).query(query);
}

export interface OfflineTreeItem {
  id: string;
  name: string;
  type: string;
  children: OfflineTreeItem[];
}

interface FlatTreeRow {
  id: string;
  name: string;
  level: number;
  parentId: string | null;
  type: "location" | "item";
}

/** Mirror the backend Tree SQL for the offline snapshot. */
export function buildOfflineTree(snapshot: OfflineSnapshotV1, withItems: boolean): OfflineTreeItem[] {
  const index = new OfflineSearchIndex(snapshot);
  const locationTreeIds = new Set<string>();
  const flat: FlatTreeRow[] = [];
  const locationIds = new Set(snapshot.entityTypes.filter(type => type.isLocation).map(type => type.id));

  const isLocation = (entity: OfflineSnapshotEntity) =>
    entity.entityTypeId !== null && locationIds.has(entity.entityTypeId);
  const effectiveLocationOf = (entity: OfflineSnapshotEntity): string | null =>
    hasId(entity.locationId) ? entity.locationId : hasId(entity.parentId) ? entity.parentId : null;

  // Locations: root locations (no parent) then their location children.
  let frontier = snapshot.entities.filter(entity => isLocation(entity) && !hasId(entity.parentId));
  for (const root of frontier) {
    locationTreeIds.add(root.id);
    flat.push({ id: root.id, name: root.name, level: 0, parentId: null, type: "location" });
  }
  for (let level = 0; level < MAX_TREE_LEVEL && frontier.length > 0; level += 1) {
    const next: OfflineSnapshotEntity[] = [];
    for (const parent of frontier) {
      for (const child of index.childrenOf(parent.id)) {
        if (!isLocation(child) || locationTreeIds.has(child.id)) {
          continue;
        }
        locationTreeIds.add(child.id);
        flat.push({ id: child.id, name: child.name, level: level + 1, parentId: parent.id, type: "location" });
        next.push(child);
      }
    }
    frontier = next;
  }

  if (withItems) {
    const itemSeen = new Set<string>();
    let itemFrontier: Array<{ entity: OfflineSnapshotEntity; level: number }> = [];
    for (const entity of snapshot.entities) {
      if (isLocation(entity)) {
        continue;
      }
      const effectiveLocation = effectiveLocationOf(entity);
      if (!effectiveLocation || !locationTreeIds.has(effectiveLocation)) {
        continue;
      }
      itemSeen.add(entity.id);
      flat.push({ id: entity.id, name: entity.name, level: 0, parentId: effectiveLocation, type: "item" });
      itemFrontier.push({ entity, level: 0 });
    }
    for (let depth = 0; depth < MAX_TREE_LEVEL && itemFrontier.length > 0; depth += 1) {
      const next: typeof itemFrontier = [];
      for (const parent of itemFrontier) {
        for (const child of index.childrenOf(parent.entity.id)) {
          if (isLocation(child) || itemSeen.has(child.id)) {
            continue;
          }
          // A child with an explicit location belongs under that location, not
          // under the parent item; the seed pass above already placed it.
          if (hasId(child.locationId) && child.locationId !== parent.entity.id) {
            continue;
          }
          itemSeen.add(child.id);
          const level = parent.level + 1;
          flat.push({ id: child.id, name: child.name, level, parentId: parent.entity.id, type: "item" });
          next.push({ entity: child, level });
        }
      }
      itemFrontier = next;
    }
  }

  flat.sort((left, right) => {
    if (left.type !== right.type) {
      return left.type === "location" ? -1 : 1;
    }
    if (left.level !== right.level) {
      return left.level - right.level;
    }
    return compareStrings(lowerText(left.name), lowerText(right.name));
  });

  const nodes = new Map<string, OfflineTreeItem>();
  const roots: OfflineTreeItem[] = [];
  for (const row of flat) {
    const node: OfflineTreeItem = { id: row.id, name: row.name, type: row.type, children: [] };
    nodes.set(row.id, node);
    if (row.parentId === null) {
      roots.push(node);
    } else {
      const parent = nodes.get(row.parentId);
      if (parent) {
        parent.children.push(node);
      }
    }
  }
  return roots;
}
