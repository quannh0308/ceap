import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { vi } from 'vitest';
import { story } from '../../content/story';
import { Welcome } from '../../pages/Welcome';
import { expectNoSeriousIssues } from '../../test/a11y';
import { STEP_MS } from './HeroStory';
import { describeTile } from './ProofTiles';

const hero = story.welcome.hero;
const caption = () => document.getElementById('wl-hero-caption') as HTMLElement;

function stubMotion(reduce: boolean) {
  class FakeObserver {
    constructor(private readonly cb: IntersectionObserverCallback) {}
    observe() {
      this.cb([{ isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
    }
    disconnect() {}
  }
  vi.stubGlobal('IntersectionObserver', FakeObserver);
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: reduce, media: q, addEventListener: () => undefined, removeEventListener: () => undefined }));
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

test('without motion support the page shows the final frame, both actions and every source', async () => {
  const { container } = render(<Welcome onSignIn={() => undefined} />);
  expect(screen.getByRole('heading', { level: 1, name: story.welcome.headline })).toBeInTheDocument();
  expect(caption()).toHaveTextContent(hero.steps[3].line);
  expect(screen.getAllByText('1,016 of 1,036').length).toBeGreaterThan(0);
  expect(screen.getAllByText('0 of 147').length).toBeGreaterThan(0);
  expect(screen.queryByRole('button', { name: /Pause|Play|Replay/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Try the demo' })).toHaveAttribute('href', 'https://github.com/quannh0308/ceap#try-it');
  expect(screen.getAllByRole('link', { name: /^Source/ })).toHaveLength(5);
  expect(screen.getAllByRole('link', { name: /Runs in your AWS account|A control group, always/ })).toHaveLength(2);
  await expectNoSeriousIssues(container);
});

test('the page says half as much as before: at most 255 words', () => {
  const { container } = render(<Welcome onSignIn={() => undefined} />);
  const words = (container.textContent ?? '').split(/\s+/).filter(Boolean);
  expect(words.length).toBeLessThanOrEqual(255);
});

test('choosing a step shows it and tells screen readers', async () => {
  render(<Welcome onSignIn={() => undefined} />);
  await userEvent.click(screen.getByRole('button', { name: /Data in/ }));
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  expect(screen.getByRole('button', { name: /Data in/ })).toHaveAttribute('aria-current', 'step');
  expect(screen.getByText(`Step 1 of 4, Data in. ${hero.steps[0].line}`)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: /Act/ }));
  expect(screen.getByText('1,016 filled from your rows')).toBeInTheDocument();
  expect(screen.getByText('20 asked the owner')).toBeInTheDocument();
});

test('the hero plays once on view, pauses and replays', () => {
  stubMotion(false);
  vi.useFakeTimers();
  render(<Welcome onSignIn={() => undefined} />);
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  expect(screen.getByRole('button', { name: 'Pause' })).toBeInTheDocument();
  act(() => vi.advanceTimersByTime(STEP_MS));
  expect(caption()).toHaveTextContent(hero.steps[1].line);
  act(() => vi.advanceTimersByTime(STEP_MS));
  act(() => vi.advanceTimersByTime(STEP_MS));
  expect(caption()).toHaveTextContent(hero.steps[3].line);
  fireEvent.click(screen.getByRole('button', { name: 'Replay' }));
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
  act(() => vi.advanceTimersByTime(STEP_MS * 2));
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  fireEvent.click(screen.getByRole('button', { name: 'Play' }));
  act(() => vi.advanceTimersByTime(STEP_MS));
  expect(caption()).toHaveTextContent(hero.steps[1].line);
});

test('reduced motion shows the final frame at once with no play control', () => {
  stubMotion(true);
  render(<Welcome onSignIn={() => undefined} />);
  expect(caption()).toHaveTextContent(hero.steps[3].line);
  expect(screen.queryByRole('button', { name: /Pause|Play|Replay/ })).toBeNull();
  expect(document.querySelector('.wl-tile')).toHaveAttribute('data-played', 'true');
});

test('use case packs are tabs that arrow keys move through', async () => {
  render(<Welcome onSignIn={() => undefined} />);
  const tabs = within(screen.getByRole('tablist', { name: 'Use case packs' })).getAllByRole('tab');
  expect(tabs).toHaveLength(story.packs.length);
  tabs[0].focus();
  await userEvent.keyboard('{ArrowRight}');
  expect(tabs[1]).toHaveAttribute('aria-selected', 'true');
  expect(tabs[1]).toHaveFocus();
  expect(screen.getByRole('tabpanel')).toHaveTextContent(story.packs[1].question);
  await userEvent.keyboard('{End}');
  expect(screen.getByRole('tabpanel')).toHaveTextContent(story.packs[4].title);
  await userEvent.keyboard('{Home}{ArrowLeft}');
  expect(tabs[4]).toHaveAttribute('aria-selected', 'true');
  await userEvent.keyboard('{ArrowDown}{ArrowUp}x');
  expect(tabs[4]).toHaveAttribute('aria-selected', 'true');
});

test('tile figures describe their numbers in words', () => {
  expect(story.welcome.tiles.map(describeTile)).toEqual([
    '301 of 489 answered with CEAP, 3 of 53 in the control group',
    '195 of 200 right, against 28.0% by copying a matching row',
    '10,000,000 rows: ready in 24 minutes, live run in 3 minutes, about $0.47',
  ]);
  expect(describeTile({ id: 'asks', title: 'Only a title', line: '', sources: [] })).toBe('Only a title');
});

test('an error from sign-in shows as an alert', () => {
  render(<Welcome onSignIn={() => undefined} error="Sign-in failed" />);
  expect(screen.getByRole('alert')).toHaveTextContent('Sign-in failed');
});
