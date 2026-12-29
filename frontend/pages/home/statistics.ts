import type { GroupStatistics } from "~~/lib/api/types/data-contracts";

export type StatCard = {
  label: string;
  value: number;
  type: "currency" | "number";
};

export type StatCardLabels = {
  totalValue: string;
  totalItems: string;
  totalLocations: string;
  totalTags: string;
};

export function statCardData(stats: GroupStatistics, labels: StatCardLabels): StatCard[] {
  return [
    {
      label: labels.totalValue,
      value: stats.totalItemPrice,
      type: "currency",
    },
    {
      label: labels.totalItems,
      value: stats.totalItems,
      type: "number",
    },
    {
      label: labels.totalLocations,
      value: stats.totalLocations,
      type: "number",
    },
    {
      label: labels.totalTags,
      value: stats.totalTags,
      type: "number",
    },
  ];
}
