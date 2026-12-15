import { useState, type KeyboardEvent } from 'react';
import { sourceUrl, type Pack, type SafeFact } from '../../content/story';
import { WelcomeIcon } from './icons';

function nextIndex(key: string, index: number, count: number): number | null {
  if (key === 'ArrowRight' || key === 'ArrowDown') return (index + 1) % count;
  if (key === 'ArrowLeft' || key === 'ArrowUp') return (index - 1 + count) % count;
  if (key === 'Home') return 0;
  if (key === 'End') return count - 1;
  return null;
}

export function PackStrip({ packs }: { packs: Pack[] }) {
  const [current, setCurrent] = useState(0);
  const pack = packs[current];
  const move = (e: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const next = nextIndex(e.key, index, packs.length);
    if (next === null) return;
    e.preventDefault();
    setCurrent(next);
    document.getElementById(`wl-pack-${packs[next].id}`)?.focus();
  };
  return (
    <div className="wl-packs">
      <div role="tablist" aria-label="Use case packs" className="wl-pack-tabs">
        {packs.map((p, i) => (
          <button
            key={p.id}
            id={`wl-pack-${p.id}`}
            type="button"
            role="tab"
            aria-selected={i === current}
            aria-controls="wl-pack-panel"
            tabIndex={i === current ? 0 : -1}
            className="wl-pack-tab"
            onClick={() => setCurrent(i)}
            onKeyDown={(e) => move(e, i)}
          >
            <WelcomeIcon name={p.icon} size={28} />
            <span>{p.short}</span>
          </button>
        ))}
      </div>
      <div role="tabpanel" id="wl-pack-panel" aria-labelledby={`wl-pack-${pack.id}`} className="wl-pack-panel" key={pack.id}>
        <h3 className="wl-pack-title">{pack.title}</h3>
        <p className="wl-pack-q">{pack.question}</p>
        <p className="wl-muted"><strong>Needs:</strong> {pack.needs}</p>
      </div>
    </div>
  );
}

export function SafeStrip({ facts }: { facts: SafeFact[] }) {
  return (
    <ul className="wl-safe">
      {facts.map((f) => (
        <li key={f.source}>
          <a href={sourceUrl(f.source)} title={f.text}>
            <WelcomeIcon name={f.icon} size={22} />
            <span>{f.short}</span>
          </a>
        </li>
      ))}
    </ul>
  );
}
