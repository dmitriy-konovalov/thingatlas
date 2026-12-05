import type { Group } from "./data-contracts";

export type SubscriptionActivity = NonNullable<Group["subscriptionActivity"]>;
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

export interface PaginationResult<T> {
  items: T[];
  page: number;
  pageSize: number;
  total: number;
}
