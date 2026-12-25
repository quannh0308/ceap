import { useState } from 'react';
import { percent } from '../../lib/format';
import './charts.css';

export interface Shot {
  key: string;
  label?: string;
  score?: number;
  thumbnail?: string;
  heatmap?: string;
}

const MAX = 6;

function shotWords(s: Shot): string {
  return [s.label, s.score != null && `chance ${percent(s.score)}`].filter(Boolean).join(', ');
}

function ShotFigure({ shot, heat }: { shot: Shot; heat: boolean }) {
  const words = shotWords(shot);
  return (
    <figure className="saliency-shot">
      <div className="saliency-frame">
        {shot.thumbnail ? <img src={shot.thumbnail} alt={`Image ${shot.key}${words ? `, ${words}` : ''}`} /> : <span className="muted">No picture recorded</span>}
        {heat && shot.heatmap && <img className="saliency-heat" src={shot.heatmap} alt="" aria-hidden="true" />}
      </div>
      <figcaption><span className="saliency-key">{shot.key}</span>{words && <span className="muted"> {words}</span>}</figcaption>
    </figure>
  );
}

/** Saliency shows up to six scored images with a heat map of the parts that drove each score. */
export function Saliency({ shots }: { shots: Shot[] }) {
  const [heat, setHeat] = useState(true);
  const shown = shots.slice(0, MAX);
  if (shown.length === 0) return null;
  const anyHeat = shown.some((s) => s.heatmap);
  return (
    <div className="saliency">
      <p>{`${shown.length} scored ${shown.length === 1 ? 'image' : 'images'}${anyHeat ? '; the warm parts drove the score most' : ''}.`}</p>
      {anyHeat && <label className="saliency-toggle"><input type="checkbox" checked={heat} onChange={(e) => setHeat(e.target.checked)} /> Show the heat map</label>}
      <div className="saliency-grid">{shown.map((s) => <ShotFigure key={s.key} shot={s} heat={heat} />)}</div>
    </div>
  );
}
