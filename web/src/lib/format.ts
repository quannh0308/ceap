const COUNT = new Intl.NumberFormat('en-US', { maximumFractionDigits: 6 });
const USD = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2 });

export function formatCount(n: number): string {
  return COUNT.format(n);
}

export function formatPercent(share: number): string {
  return `${(share * 100).toFixed(1)}%`;
}

export function formatUsd(usd: number): string {
  return USD.format(usd);
}

export function formatCell(value: unknown): string {
  if (value === null || value === undefined) return '';
  return typeof value === 'number' ? formatCount(value) : String(value);
}
