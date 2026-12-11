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
