import { useRef, type CSSProperties } from 'react';
import { sourceUrl, type Tile } from '../../content/story';
import { Bar, TreatedVsControl } from './Bars';
import { fmt, pct, usePlayedOnView } from './motion';

export function describeTile(t: Tile): string {
  if (t.id === 'asks' && t.treated && t.control) {
    return `${fmt(t.treated[0])} of ${fmt(t.treated[1])} answered with CEAP, ${fmt(t.control[0])} of ${fmt(t.control[1])} in the control group`;
  }
  if (t.id === 'enrich' && t.right) return `${t.right[0]} of ${t.right[1]} right, against ${Number(t.baseline).toFixed(1)}% by copying a matching row`;
  if (t.id === 'scale' && t.minutes) return `${t.title}: ready in ${t.minutes[0]} minutes, live run in ${t.minutes[1]} minutes, about $${t.cost}`;
  return t.title;
}

function Dots({ right }: { right: [number, number] }) {
  return (
    <div className="wl-dots">
      {Array.from({ length: right[1] }, (_, i) => (
        <i key={i} className={i < right[0] ? 'wl-dot wl-dot-ok' : 'wl-dot wl-dot-miss'} style={{ '--i': i } as CSSProperties} />
      ))}
    </div>
  );
}

function Enrich({ tile }: { tile: Tile }) {
  const right = tile.right as [number, number];
  return (
    <>
      <p className="wl-tile-big">{right[0]} <span>of {right[1]}</span></p>
      <Dots right={right} />
      <Bar label="Copying a matching row" part={tile.baseline ?? 0} whole={100} text={`${(tile.baseline ?? 0).toFixed(1)}%`} tone="dim" />
    </>
  );
}

function Scale({ tile }: { tile: Tile }) {
  const [ready, live] = tile.minutes as [number, number];
  const total = ready + live;
  return (
    <>
      <p className="wl-tile-big">${tile.cost} <span>of compute</span></p>
      <div className="wl-timeline">
        <div className="wl-seg wl-seg-ready" style={{ '--w': `${(ready / total) * 100}%` } as CSSProperties} />
        <div className="wl-seg wl-seg-live" style={{ '--w': `${(live / total) * 100}%` } as CSSProperties} />
      </div>
      <div className="wl-split-legend">
        <span><i className="wl-key wl-lit" />Ready in {ready} min</span>
        <span><i className="wl-key wl-ask" />Live run {live} min</span>
      </div>
    </>
  );
}

function Body({ tile }: { tile: Tile }) {
  if (tile.id === 'enrich') return <Enrich tile={tile} />;
  if (tile.id === 'scale') return <Scale tile={tile} />;
  return <Asks treated={tile.treated as [number, number]} control={tile.control as [number, number]} />;
}

export function share(part: [number, number]): string {
  return `${pct(part[0], part[1]).toFixed(1)}%`;
}

function Asks({ treated, control }: { treated: [number, number]; control: [number, number] }) {
  return (
    <>
      <p className="wl-tile-big">{share(treated)} <span>vs {share(control)} control</span></p>
      <TreatedVsControl treated={treated} control={control} />
    </>
  );
}

function ProofTile({ tile }: { tile: Tile }) {
  const ref = useRef<HTMLElement>(null);
  const played = usePlayedOnView(ref);
  return (
    <article ref={ref} className="wl-tile" data-played={played ? 'true' : 'false'} data-tile={tile.id}>
      <h3 className="wl-tile-title">{tile.title}</h3>
      <div role="img" aria-label={describeTile(tile)} className="wl-tile-figure">
        <Body tile={tile} />
      </div>
      <p className="wl-tile-line">
        {tile.line}{' '}
        {tile.sources.map((s, i) => <a key={s} href={sourceUrl(s)}>{i === 0 ? 'Source' : `Source ${i + 1}`}</a>)}
      </p>
    </article>
  );
}

export function ProofTiles({ tiles }: { tiles: Tile[] }) {
  return (
    <div className="wl-tiles">
      {tiles.map((t) => <ProofTile key={t.id} tile={t} />)}
    </div>
  );
}
