// Multiples of six keep the continuation aligned in one, two or three columns.
export const chunkSize = 6;
export const photoGap = 14;

export function photoLayout(width: number, size: number) {
  const columns = Math.max(1, Math.floor((width + photoGap) / (size + photoGap)));
  const tile = (width + photoGap) / columns - photoGap;
  // Match the stack padding, caption gap and one-line caption in styles.css.
  return { columns, rowHeight: tile + 12 + 6 + 17 };
}

export function groupRows<T>(groups: T[], count: (group: T) => number) {
  const rows: { group: T; start: number; end: number; last: boolean }[] = [];
  for (const group of groups) {
    const length = count(group);
    for (let start = 0; start < length; start += chunkSize) {
      const end = Math.min(length, start + chunkSize);
      rows.push({ group, start, end, last: end === length });
    }
  }
  return rows;
}
