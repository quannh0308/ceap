export function walk(rows: number[][]): number {
  let total = 0;
  for (const row of rows) {
    for (const cell of row) {
      if (cell > 0) {
        if (cell > 10) {
          if (cell % 2 === 1) {
            total += 1;
          }
        }
      }
    }
  }
  return total;
}
