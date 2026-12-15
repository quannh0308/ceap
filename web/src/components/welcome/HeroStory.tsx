import { useEffect, useRef, useState, type CSSProperties } from 'react';
import { sourceUrl, type Hero } from '../../content/story';
import { TreatedVsControl } from './Bars';
import { WelcomeIcon } from './icons';
import { fmt, pct, useAnimates, useCountUp, useInView } from './motion';

export const STEP_MS = 2800;
const LAST = 3;

interface Row {
  code: string;
  desc: string;
  fix?: { kind: 'filled' | 'asked'; text: string };
}

export const ROWS: Row[] = [
  { code: '85123A', desc: 'WHITE HANGING HEART T-LIGHT HOLDER' },
  { code: '71053', desc: 'WHITE METAL LANTERN' },
  { code: '85123A', desc: '', fix: { kind: 'filled', text: 'WHITE HANGING HEART T-LIGHT HOLDER' } },
  { code: '22752', desc: 'SET 7 BABUSHKA NESTING BOXES' },
  { code: '20992', desc: '', fix: { kind: 'asked', text: 'Asked the owner' } },
];

export interface Player {
  step: number;
  playing: boolean;
  run: number;
  started: boolean;
  select: (step: number) => void;
  toggle: () => void;
}

function useStepTimer(step: number, active: boolean, next: () => void) {
  useEffect(() => {
    if (!active || step >= LAST) return;
    const timer = setTimeout(next, STEP_MS);
    return () => clearTimeout(timer);
  }, [step, active, next]);
}

export function usePlayer(inView: boolean, animates: boolean): Player {
  const [step, setStep] = useState(animates ? 0 : LAST);
  const [playing, setPlaying] = useState(animates);
  const [run, setRun] = useState(0);
  const [seen, setSeen] = useState(false);
  const started = animates && seen;
  useEffect(() => {
    if (inView) setSeen(true);
  }, [inView]);
  useEffect(() => {
    if (!animates) {
      setStep(LAST);
      setPlaying(false);
    }
  }, [animates]);
  useEffect(() => {
    if (step >= LAST) setPlaying(false);
  }, [step]);
  const nextRef = useRef(() => setStep((s) => Math.min(LAST, s + 1)));
  useStepTimer(step, playing && started && inView, nextRef.current);
  const select = (s: number) => {
    setPlaying(false);
    setStep(s);
  };
  const toggle = () => {
    if (playing) return setPlaying(false);
    if (step >= LAST) {
      setStep(0);
      setRun((r) => r + 1);
    }
    setPlaying(true);
  };
  return { step, playing, run, started, select, toggle };
}

function Cell({ row, step }: { row: Row; step: number }) {
  if (!row.fix) return <span className="wl-desc">{row.desc}</span>;
  if (step < 2) return <span className="wl-desc wl-empty">{step >= 1 ? 'missing' : ''}</span>;
  const filled = row.fix.kind === 'filled';
  return (
    <span className="wl-desc wl-fixed">
      {filled && <span className="wl-typed">{row.fix.text}</span>}
      <span className={`wl-tag ${filled ? 'wl-tag-fill' : 'wl-tag-ask'}`}>{filled ? 'from a matching row' : row.fix.text}</span>
    </span>
  );
}

function Table({ hero, step, counting }: { hero: Hero; step: number; counting: boolean }) {
  const count = useCountUp(hero.rows, counting);
  return (
    <div className="wl-table" aria-hidden="true">
      <div className="wl-table-head">
        <span>Example rows</span>
        <span className="wl-count">{fmt(count)} rows</span>
      </div>
      <div className="wl-row wl-row-head"><span>StockCode</span><span>Description</span></div>
      {ROWS.map((row, i) => (
        <div key={i} className={`wl-row${row.fix && step >= 1 ? ' is-gap' : ''}${row.fix && step >= 2 ? ' is-fixed' : ''}`} style={{ '--i': i } as CSSProperties}>
          <span className="wl-code">{row.code}</span>
          <Cell row={row} step={step} />
        </div>
      ))}
    </div>
  );
}

function Panel({ hero, step }: { hero: Hero; step: number }) {
  if (step === 0) return <p className="wl-big">{fmt(hero.rows)} <span>rows in</span></p>;
  if (step === 1) {
    return (
      <div className="wl-chips">
        <span className="wl-chip wl-ok"><WelcomeIcon name="shield" size={16} />StockCode: complete</span>
        <span className="wl-chip wl-warn"><WelcomeIcon name="list" size={16} />Description: has gaps</span>
      </div>
    );
  }
  if (step === 2) return <Split hero={hero} />;
  return <TreatedVsControl treated={hero.treated} control={hero.control} />;
}

function Split({ hero }: { hero: Hero }) {
  const total = hero.filled + hero.asked;
  return (
    <div className="wl-split">
      <div className="wl-bar-track wl-split-track">
        <div className="wl-bar-fill wl-lit" style={{ '--w': `${pct(hero.filled, total)}%` } as CSSProperties} />
        <div className="wl-split-ask" />
      </div>
      <div className="wl-split-legend">
        <span><i className="wl-key wl-lit" />{fmt(hero.filled)} filled from your rows</span>
        <span><i className="wl-key wl-ask" />{fmt(hero.asked)} asked the owner</span>
      </div>
    </div>
  );
}

function StepButtons({ hero, player }: { hero: Hero; player: Player }) {
  return (
    <ol className="wl-steps" aria-label="Steps">
      {hero.steps.map((s, i) => (
        <li key={s.label}>
          <button type="button" className="wl-step" aria-current={i === player.step ? 'step' : undefined} onClick={() => player.select(i)}>
            <span className="wl-step-n">{i + 1}</span>
            {s.label}
            {player.playing && player.started && i === player.step && (
              <span key={`${player.run}-${i}`} className="wl-step-meter" style={{ animationDuration: `${STEP_MS}ms` }} />
            )}
          </button>
        </li>
      ))}
    </ol>
  );
}

function PlayButton({ player }: { player: Player }) {
  const done = player.step >= LAST && !player.playing;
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
  const player = usePlayer(inView, animates);
  const [said, setSaid] = useState('');
  const step = player.step;
  const select = (i: number) => {
    player.select(i);
    setSaid(`Step ${i + 1} of 4, ${hero.steps[i].label}. ${hero.steps[i].line}`);
  };
  return (
    <figure ref={ref} className="wl-hero-figure" aria-labelledby="wl-hero-caption">
      <StepButtons hero={hero} player={{ ...player, select }} />
      <div key={player.run} className="wl-stage" data-step={step} data-anim={animates && player.started ? 'on' : 'off'} data-waiting={animates && !player.started ? 'yes' : 'no'}>
        <Table hero={hero} step={step} counting={animates && player.started && step === 0} />
        <div key={step} className="wl-panel" aria-hidden="true"><Panel hero={hero} step={step} /></div>
      </div>
      <figcaption id="wl-hero-caption" className="wl-caption">
        <span>{hero.steps[step].line}</span> <a href={sourceUrl(hero.source)}>Source</a>
      </figcaption>
      {animates && <div className="wl-controls"><PlayButton player={player} /></div>}
      <p className="visually-hidden" aria-live="polite">{said}</p>
    </figure>
  );
}
