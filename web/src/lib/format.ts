const COUNT = new Intl.NumberFormat('en-US', { maximumFractionDigits: 6 });
const COMPACT = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 });
const USD = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2 });
const RELATIVE = new Intl.RelativeTimeFormat('en-US', { numeric: 'auto' });
/** DATE_TIME is CEAP's one date and time format: day, month, year and 24-hour time in UTC, the zone named after it. */
const DATE_TIME = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'UTC' });
const DAY = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 3600],
  ['month', 30 * 24 * 3600],
  ['week', 7 * 24 * 3600],
  ['day', 24 * 3600],
  ['hour', 3600],
  ['minute', 60],
];

export function count(n: number): string {
  return COUNT.format(n);
}

export function compact(n: number): string {
  return COMPACT.format(n);
}

export function percent(share: number): string {
  if (share > 0 && share < 0.001) return 'under 0.1%';
  const value = share < 1 ? Math.min(99.9, Math.round(share * 1000) / 10) : Math.round(share * 1000) / 10;
  return `${Number.isInteger(value) ? value.toFixed(0) : value.toFixed(1)}%`;
}

/** duration writes seconds as "56 s", "29 min" or "1 h 53 min". */
export function duration(seconds: number): string {
  if (seconds < 60) return `${Math.round(seconds)} s`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  const h = Math.floor(minutes / 60);
  return minutes % 60 === 0 ? `${h} h` : `${h} h ${minutes % 60} min`;
}

export function points(share: number): string {
  const value = Math.round(Math.abs(share) * 100);
  return `${value} ${value === 1 ? 'point' : 'points'}`;
}

export function money(usd: number): string {
  return USD.format(usd);
}

const SMALL_USD = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4 });

export function cents(usd: number): string {
  return SMALL_USD.format(usd);
}

export function relative(iso: string, now: number = Date.now()): string {
  const seconds = (new Date(iso).getTime() - now) / 1000;
  if (Number.isNaN(seconds)) return iso;
  for (const [unit, size] of UNITS) {
    if (Math.abs(seconds) >= size) return RELATIVE.format(Math.round(seconds / size), unit);
  }
  return 'just now';
}

export function dateTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : `${DATE_TIME.format(d)} UTC`;
}

export function day(isoDay: string): string {
  const d = new Date(`${isoDay.slice(0, 10)}T00:00:00Z`);
  return Number.isNaN(d.getTime()) ? isoDay : DAY.format(d);
}

export function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
}

export function formatCell(value: unknown): string {
  if (value === null || value === undefined) return '';
  return typeof value === 'number' ? count(value) : String(value);
}

export const formatCount = count;
export const formatUsd = money;

export function formatPercent(share: number): string {
  return `${(share * 100).toFixed(1)}%`;
}

/** sentence starts a reason with a capital and ends it with one full stop. */
export function sentence(text: string): string {
  const t = text.trim().replace(/[.\s]+$/, '');
  return t ? `${t.charAt(0).toUpperCase()}${t.slice(1)}.` : '';
}
