export type Cadence = 'manual' | 'daily' | 'weekly';

export interface Schedule {
  cadence: Cadence;
  day: string;
  time: string;
}

export const WEEKDAYS = ['MON', 'TUE', 'WED', 'THU', 'FRI', 'SAT', 'SUN'];
const DAY_NAMES: Record<string, string> = { MON: 'Monday', TUE: 'Tuesday', WED: 'Wednesday', THU: 'Thursday', FRI: 'Friday', SAT: 'Saturday', SUN: 'Sunday' };
const JS_DAY: Record<string, number> = { SUN: 0, MON: 1, TUE: 2, WED: 3, THU: 4, FRI: 5, SAT: 6 };
const DAILY = /^daily ([01]\d|2[0-3]):([0-5]\d)$/;
const WEEKLY = /^weekly\((MON|TUE|WED|THU|FRI|SAT|SUN)\) ([01]\d|2[0-3]):([0-5]\d)$/;

export function parseSchedule(value: unknown): Schedule {
  const text = typeof value === 'string' ? value : '';
  const daily = DAILY.exec(text);
  if (daily) return { cadence: 'daily', day: 'MON', time: `${daily[1]}:${daily[2]}` };
  const weekly = WEEKLY.exec(text);
  if (weekly) return { cadence: 'weekly', day: weekly[1], time: `${weekly[2]}:${weekly[3]}` };
  return { cadence: 'manual', day: 'MON', time: '06:00' };
}

export function formatSchedule(s: Schedule): string {
  if (s.cadence === 'daily') return `daily ${s.time}`;
  if (s.cadence === 'weekly') return `weekly(${s.day}) ${s.time}`;
  return 'manual';
}

export function nextRun(s: Schedule, now: Date): Date | null {
  if (s.cadence === 'manual') return null;
  const [hour, minute] = s.time.split(':').map(Number);
  const next = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), hour, minute));
  while (next <= now || (s.cadence === 'weekly' && next.getUTCDay() !== JS_DAY[s.day])) next.setUTCDate(next.getUTCDate() + 1);
  return next;
}

export function describeSchedule(s: Schedule, now: Date): string {
  const next = nextRun(s, now);
  if (!next) return 'Runs only when someone starts it.';
  const when = s.cadence === 'daily' ? 'every day' : `every ${DAY_NAMES[s.day]}`;
  const at = next.toISOString().slice(0, 16).replace('T', ' ');
  return `Runs ${when} at ${s.time} UTC. Next run: ${DAY_NAMES[WEEKDAYS[(next.getUTCDay() + 6) % 7]]} ${at} UTC.`;
}
