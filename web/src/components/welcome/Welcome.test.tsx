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
  expect(caption()).toHaveTextContent(hero.steps[7].line);
  expect(screen.getAllByRole('button', { current: 'step' })).toHaveLength(1);
  expect(screen.getByRole('group', { name: 'Loop 1, New data' })).toBeInTheDocument();
  expect(screen.getByRole('group', { name: 'Loop 2, Model in use' })).toBeInTheDocument();
  expect(screen.getAllByText('301 of 489').length).toBeGreaterThan(0);
  expect(screen.queryByRole('button', { name: /Pause|Play|Replay/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Try the demo' })).toHaveAttribute('href', 'https://github.com/quannh0308/ceap#try-it');
  expect(screen.getAllByRole('link', { name: /^Source/ })).toHaveLength(5);
  expect(screen.getAllByRole('link', { name: /Runs in your AWS account|A control group, always/ })).toHaveLength(2);
  await expectNoSeriousIssues(container);
});

test('the step strip names the three steps and links each coming label to its task', () => {
  render(<Welcome onSignIn={() => undefined} />);
  const strip = within(screen.getByRole('region', { name: 'How CEAP works' }));
  expect(strip.getAllByRole('listitem').map((li) => li.querySelector('.wl-step-title')?.textContent)).toEqual(story.steps.map((s) => s.title));
  const coming = strip.getAllByRole('link', { name: /^coming, task 50/ });
  expect(coming.map((a) => a.textContent)).toEqual(['coming, task 50d', 'coming, task 50f']);
  expect(coming[0]).toHaveAttribute('href', 'https://github.com/quannh0308/ceap/blob/main/.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md');
});

test('the page stays short: at most 350 words', () => {
  const { container } = render(<Welcome onSignIn={() => undefined} />);
  const words = (container.textContent ?? '').split(/\s+/).filter(Boolean);
  expect(words.length).toBeLessThanOrEqual(350);
});

test('choosing a step shows it and tells screen readers', async () => {
  render(<Welcome onSignIn={() => undefined} />);
  await userEvent.click(screen.getByRole('button', { name: 'Explore' }));
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  expect(screen.getByRole('button', { name: 'Explore' })).toHaveAttribute('aria-current', 'step');
  expect(screen.getByText(`Step 1 of 8, Explore. ${hero.steps[0].line}`)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: /Fix the data/ }));
  expect(screen.getByText('2,965 orders')).toBeInTheDocument();
  expect(screen.getByText('Proposed: a data request for 2,980 orders')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: /Run a pipeline/ }));
  expect(screen.getByText('Keeps running')).toBeInTheDocument();
  expect(screen.getByText('next action for 99,441 orders')).toBeInTheDocument();
  expect(screen.getByText(hero.feed.long)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Watch' }));
  expect(screen.getByText('limit 0.1')).toBeInTheDocument();
});

test('the hero plays both loops once on view, pauses and replays', () => {
  stubMotion(false);
  vi.useFakeTimers();
  render(<Welcome onSignIn={() => undefined} />);
  expect(caption()).toHaveTextContent(hero.steps[0].line);
  expect(screen.getByRole('button', { name: 'Pause' })).toBeInTheDocument();
  act(() => vi.advanceTimersByTime(STEP_MS));
  expect(caption()).toHaveTextContent(hero.steps[1].line);
  for (let i = 2; i < hero.steps.length; i++) act(() => vi.advanceTimersByTime(STEP_MS));
  expect(caption()).toHaveTextContent(hero.steps[7].line);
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
  expect(caption()).toHaveTextContent(hero.steps[7].line);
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
