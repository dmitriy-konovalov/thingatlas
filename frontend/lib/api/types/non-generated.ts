import type { Group } from "./data-contracts";

export type CommercialStatus = NonNullable<Group["commercialStatus"]>;
export type CollectionClosure = NonNullable<Group["closure"]>;
export type CollectionClosureState = CollectionClosure["state"];

export enum AttachmentTypes {
  Photo = "photo",
  Manual = "manual",
  Warranty = "warranty",
  Attachment = "attachment",
  Receipt = "receipt",
}

export type Result<T> = {
  item: T;
};

export const HISTORY_FILTERS = ["all", "movement", "change"] as const;
export type HistoryFilter = (typeof HISTORY_FILTERS)[number];

export type EntityHistoryQuery = {
  kind?: HistoryFilter;
  limit?: number;
  cursor?: string;
};

export interface PaginationResult<T> {
  items: T[];
  page: number;
  pageSize: number;
  total: number;
}
