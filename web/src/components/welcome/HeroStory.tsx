import { useEffect, useRef, useState, type CSSProperties } from 'react';
import { sourceUrl, type FigBar, type Hero, type HeroStep, type StepFigure } from '../../content/story';
import { WelcomeIcon } from './icons';
import { pct, useAnimates, useInView } from './motion';

export const STEP_MS = 2600;

export interface Player {
  step: number;
  playing: boolean;
  run: number;
  started: boolean;
  select: (step: number) => void;
  toggle: () => void;
}

function useStepTimer(step: number, last: number, active: boolean, next: () => void) {
  useEffect(() => {
    if (!active || step >= last) return;
    const timer = setTimeout(next, STEP_MS);
    return () => clearTimeout(timer);
  }, [step, last, active, next]);
}

export function usePlayer(inView: boolean, animates: boolean, last: number): Player {
  const [step, setStep] = useState(animates ? 0 : last);
  const [playing, setPlaying] = useState(animates);
  const [run, setRun] = useState(0);
  const [seen, setSeen] = useState(false);
  const started = animates && seen;
  useEffect(() => {
    if (inView) setSeen(true);
  }, [inView]);
  useEffect(() => {
    if (!animates) {
      setStep(last);
      setPlaying(false);
    }
  }, [animates, last]);
  useEffect(() => {
    if (step >= last) setPlaying(false);
  }, [step, last]);
  const nextRef = useRef(() => setStep((s) => Math.min(last, s + 1)));
  useStepTimer(step, last, playing && started && inView, nextRef.current);
  const select = (s: number) => {
    setPlaying(false);
    setStep(s);
  };
  const toggle = () => {
    if (playing) return setPlaying(false);
    if (step >= last) {
      setStep(0);
      setRun((r) => r + 1);
    }
    setPlaying(true);
  };
  return { step, playing, run, started, select, toggle };
}

function nodeState(i: number, step: number): string {
  if (i === step) return 'now';
  return i < step ? 'done' : 'next';
}

function Node({ s, i, player }: { s: HeroStep; i: number; player: Player }) {
  const meter = player.playing && player.started && i === player.step;
  return (
    <button type="button" className="wl-node" data-state={nodeState(i, player.step)} aria-current={i === player.step ? 'step' : undefined} onClick={() => player.select(i)}>
      {s.branch && <span className="wl-node-branch">{s.branch}</span>}
      <span className="wl-node-label">{s.label}</span>
      {meter && <span key={`${player.run}-${i}`} className="wl-step-meter" style={{ animationDuration: `${STEP_MS}ms` }} />}
    </button>
  );
}

function Lane({ hero, loop, player }: { hero: Hero; loop: 0 | 1; player: Player }) {
  const items = hero.steps.map((s, i) => ({ s, i })).filter((x) => x.s.loop === loop);
  const line = items.filter((x) => !x.s.branch);
  const fork = items.filter((x) => x.s.branch);
  return (
    <div className="wl-lane" role="group" aria-label={`Loop ${loop + 1}, ${hero.loops[loop].title}`}>
      <p className="wl-lane-title"><span className="wl-lane-n">Loop {loop + 1}</span>{hero.loops[loop].title}</p>
      <div className="wl-lane-row">
        {line.map(({ s, i }) => (
          <div key={s.label} className="wl-lane-cell">
            <Node s={s} i={i} player={player} />
            <span className="wl-arrow" aria-hidden="true" />
          </div>
        ))}
        <div className="wl-fork">
          <span className="wl-fork-ask">{hero.loops[loop].ask}</span>
          {fork.map(({ s, i }) => <Node key={s.label} s={s} i={i} player={player} />)}
        </div>
      </div>
    </div>
  );
}

function Feed({ hero, step }: { hero: Hero; step: number }) {
  const from = hero.steps.findIndex((s) => s.loop === 0 && s.branch === 'yes');
  return (
    <div className="wl-feed" data-on={step >= from ? 'yes' : 'no'}>
      <span className="wl-feed-label">
        <span className="wl-feed-long">{hero.feed.long}</span>
        <span className="wl-feed-short" aria-hidden="true">{hero.feed.short}</span>
      </span>
    </div>
  );
}

function Meter({ bar, max, limit }: { bar: FigBar; max: number; limit?: number }) {
  return (
    <div className="wl-bar">
      <div className="wl-bar-label"><span>{bar.label}</span><strong>{bar.text}</strong></div>
      <div className="wl-bar-track wl-limit-track">
        <div className={`wl-bar-fill ${bar.tone === 'warn' ? 'wl-warn-fill' : 'wl-lit'}`} style={{ '--w': `${pct(bar.value, max)}%` } as CSSProperties} />
        {limit !== undefined && <span className="wl-limit" style={{ left: `${pct(limit, max)}%` }} />}
      </div>
      {limit !== undefined && <span className="wl-limit-label" style={{ left: `${pct(limit, max)}%` }}>limit {limit}</span>}
    </div>
  );
}

function Range({ range, max }: { range: [number, number, number]; max: number }) {
  const [low, mid, high] = range;
  const style = { '--lo': `${pct(low, max)}%`, '--hi': `${pct(high, max)}%`, '--mid': `${pct(mid, max)}%` } as CSSProperties;
  return (
    <div className="wl-range" style={style}>
      <div className="wl-range-track"><span className="wl-range-band" /><span className="wl-range-dot" /></div>
      <div className="wl-range-ends"><span>{low}</span><span>{high}</span></div>
    </div>
  );
}

function Finding({ fig }: { fig: StepFigure }) {
  const max = fig.max ?? 100;
  return (
    <div className="wl-panel wl-find">
      <p className="wl-find-big">{fig.big}</p>
      <p className="wl-find-small">{fig.small}</p>
      {fig.bars && <div className="wl-bars">{fig.bars.map((b) => <Meter key={b.label} bar={b} max={max} limit={fig.limit} />)}</div>}
      {fig.range && <Range range={fig.range} max={max} />}
      {fig.runs && (
        <dl className="wl-runs">
          {fig.runs.map((r) => (
            <div key={r.what}><dt>{r.what}</dt><dd>{r.when}</dd></div>
          ))}
        </dl>
      )}
      {fig.note && <p className="wl-find-note"><WelcomeIcon name="split" size={16} />{fig.note}</p>}
    </div>
  );
}

function PlayButton({ player, last }: { player: Player; last: number }) {
  const done = player.step >= last && !player.playing;
  const label = player.playing ? 'Pause' : done ? 'Replay' : 'Play';
  return (
    <button type="button" className="wl-play" onClick={player.toggle}>
      <WelcomeIcon name={player.playing ? 'pause' : done ? 'replay' : 'play'} size={18} />
      {label}
    </button>
  );
}

export function HeroStory({ hero }: { hero: Hero }) {
  const ref = useRef<HTMLElement>(null);
  const inView = useInView(ref);
  const animates = useAnimates();
  const last = hero.steps.length - 1;
  const player = usePlayer(inView, animates, last);
  const [said, setSaid] = useState('');
  const step = player.step;
  const current = hero.steps[step];
  const select = (i: number) => {
    player.select(i);
    setSaid(`Step ${i + 1} of ${hero.steps.length}, ${hero.steps[i].label}. ${hero.steps[i].line}`);
  };
  const shown = { ...player, select };
  return (
    <figure ref={ref} className="wl-hero-figure" aria-labelledby="wl-hero-caption">
      <div className="wl-map" data-loop={current.loop}>
        <Lane hero={hero} loop={0} player={shown} />
        <Feed hero={hero} step={step} />
        <Lane hero={hero} loop={1} player={shown} />
      </div>
      <div key={player.run} className="wl-stage" data-step={step} data-anim={animates && player.started ? 'on' : 'off'} data-waiting={animates && !player.started ? 'yes' : 'no'}>
        <div key={step} aria-hidden="true"><Finding fig={current.fig} /></div>
      </div>
      <figcaption id="wl-hero-caption" className="wl-caption">
        <span>{current.line}</span> <a href={sourceUrl(hero.source)}>Source</a>
      </figcaption>
      {animates && <div className="wl-controls"><PlayButton player={player} last={last} /></div>}
      <p className="visually-hidden" aria-live="polite">{said}</p>
    </figure>
  );
}
