export type MaintenanceDates = {
  completedDate: string;
  scheduledDate: string;
};

export function hasMaintenanceDate(entry: MaintenanceDates): boolean {
  return Boolean(entry.completedDate.trim() || entry.scheduledDate.trim());
}
