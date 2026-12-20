import fc from 'fast-check';
import { describeSchedule, formatSchedule, nextRun, parseSchedule, WEEKDAYS } from './schedule';

const now = new Date('2026-12-13T21:30:00Z');

test('a weekly schedule reads in plain words with its next run', () => {
  const s = parseSchedule('weekly(MON) 06:00');
  expect(s).toEqual({ cadence: 'weekly', day: 'MON', time: '06:00' });
  expect(describeSchedule(s, now)).toBe('Runs every Monday at 06:00 UTC. Next run: Monday 14 Dec 2026, 06:00 UTC.');
});

test('a daily schedule already past today runs tomorrow', () => {
  expect(describeSchedule(parseSchedule('daily 07:30'), now)).toBe('Runs every day at 07:30 UTC. Next run: Monday 14 Dec 2026, 07:30 UTC.');
  expect(nextRun(parseSchedule('daily 23:00'), now)?.toISOString()).toBe('2026-12-13T23:00:00.000Z');
});

test('anything else is manual', () => {
  for (const v of [undefined, 'manual', 'weekly(MOO) 06:00', 'daily 25:00', 7]) {
    expect(parseSchedule(v).cadence).toBe('manual');
  }
  expect(describeSchedule(parseSchedule('manual'), now)).toBe('Runs only when someone starts it.');
});

test('format and parse round trip, and the next run is within a week and on the right day', () => {
  fc.assert(fc.property(fc.constantFrom('daily', 'weekly'), fc.constantFrom(...WEEKDAYS), fc.integer({ min: 0, max: 23 }), fc.integer({ min: 0, max: 59 }), (cadence, day, h, m) => {
    const s = { cadence: cadence as 'daily' | 'weekly', day: cadence === 'daily' ? 'MON' : day, time: `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}` };
    expect(parseSchedule(formatSchedule(s))).toEqual(s);
    const next = nextRun(s, now) as Date;
    expect(next.getTime() - now.getTime()).toBeGreaterThan(0);
    expect(next.getTime() - now.getTime()).toBeLessThanOrEqual(7 * 24 * 3600 * 1000);
    if (cadence === 'weekly') expect(WEEKDAYS[(next.getUTCDay() + 6) % 7]).toBe(day);
  }));
});
