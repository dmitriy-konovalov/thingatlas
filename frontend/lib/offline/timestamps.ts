const UTC_TIMESTAMP_PATTERN = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?Z$/;

export function isUtcTimestamp(value: string): boolean {
  return UTC_TIMESTAMP_PATTERN.test(value) && !Number.isNaN(Date.parse(value));
}

/** Fixed-width UTC key so string comparison matches chronological order. */
export function utcTimestampSortKey(value: string): string {
  const match = UTC_TIMESTAMP_PATTERN.exec(value);
  if (!match) {
    return value;
  }
  const fraction = (match[7] ?? "").padEnd(9, "0").slice(0, 9);
  return `${match[1]}-${match[2]}-${match[3]}T${match[4]}:${match[5]}:${match[6]}.${fraction}Z`;
}
