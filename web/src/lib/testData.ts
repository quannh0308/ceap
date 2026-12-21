export function isTestId(id: string): boolean {
  return id.startsWith('smoke_') || id.startsWith('smoke-');
}

export function filterTestData<T extends { id: string }>(items: T[], showTestData: boolean): T[] {
  return showTestData ? items : items.filter((item) => !isTestId(item.id));
}

export function preferRealIds(ids: string[]): string[] {
  const real = ids.filter((id) => !isTestId(id));
  return real.length > 0 ? real : ids;
}

const LEFTOVER = /^(upload_|gate_|cube_)|^tlc_yellow$|_(gate|probe|slice)$/;

/** isTestCopy is a smoke id or a scale, gate or probe copy by its name, whatever state its load is in. */
export function isTestCopy(id: string): boolean {
  return isTestId(id) || LEFTOVER.test(id);
}

/** isLeftover is a test or proof load: a smoke id, a scale or gate test copy, or a load that failed or holds no rows. */
export function isLeftover(d: { id: string; status?: string; rowCount?: number }): boolean {
  return isTestCopy(d.id) || d.status === 'FAILED' || d.rowCount === 0;
}

/** splitLeftovers puts the real data first and the test and proof leftovers apart. */
export function splitLeftovers<T extends { id: string; status?: string; rowCount?: number }>(items: T[]): { real: T[]; leftovers: T[] } {
  return { real: items.filter((d) => !isLeftover(d)), leftovers: items.filter(isLeftover) };
}
