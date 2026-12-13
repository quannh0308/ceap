export interface TourStep {
  title: string;
  text: string;
  path: string;
}

export const BANK_TOUR: TourStep[] = [
  { title: 'Understand your data', text: 'About this data: synthetic mobile money payments, what each column means and which columns hold personal data.', path: '/data/paysim' },
  { title: 'See what is wrong', text: 'Data health: the built-in checks and the scan for unusual rows, each with the cheapest fix.', path: '/data/paysim?tab=checks' },
  { title: 'Set the goal', text: 'The fraud-check program: hold a risky payment and ask the account holder, with a daily cap on holds and a control group.', path: '/programs/fraud-check' },
  { title: 'Act on what is wrong', text: 'A practice run changes nothing. A real run starts only after a person approves it. Both runs here were recorded on a real CEAP install: open one to see what it found and why it held what it held.', path: '/programs/fraud-check?tab=runs' },
  { title: 'Prove it worked', text: 'The result compares the payments CEAP acted on with the control group it left alone on purpose. Outcomes arrive with the daily outcomes job, so this recording still shows 0 payments on both sides.', path: '/programs/fraud-check' },
];

const STEP_KEY = 'ceap.bankTour.step';
const REACHED_KEY = 'ceap.bankTour.reached';

export function readTourStep(store: Storage = localStorage): number | null {
  const raw = store.getItem(STEP_KEY);
  if (raw === null) return null;
  const n = Number(raw);
  return Number.isInteger(n) ? n : null;
}

export function saveTourStep(step: number, store: Storage = localStorage): void {
  store.setItem(STEP_KEY, String(step));
  const reached = readTourReached(store);
  if (step >= 0 && step + 1 > reached) store.setItem(REACHED_KEY, String(Math.min(step + 1, BANK_TOUR.length)));
}

export function readTourReached(store: Storage = localStorage): number {
  const n = Number(store.getItem(REACHED_KEY) ?? 0);
  return Number.isInteger(n) ? n : 0;
}

export const TOUR_ENDED = -1;
