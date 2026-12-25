import { percent } from '../../lib/format';
import './charts.css';

export interface ClipFrame {
  atSeconds: number;
  thumbnail?: string;
  weight?: number;
}

export interface Clip {
  key: string;
  label?: string;
  score?: number;
  frames: ClipFrame[];
}

const MAX = 6;

export function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

function topFrame(frames: ClipFrame[]): ClipFrame | undefined {
  return frames.reduce<ClipFrame | undefined>((best, f) => ((f.weight ?? 0) > (best?.weight ?? 0) ? f : best), undefined);
}

function Frame({ clip, frame, top }: { clip: string; frame: ClipFrame; top: boolean }) {
  const at = clock(frame.atSeconds);
  return (
    <li className={top ? 'clip-frame clip-frame-top' : 'clip-frame'}>
      {frame.thumbnail ? <img src={frame.thumbnail} alt={`Clip ${clip} at ${at}`} /> : <span className="muted">No picture</span>}
      <span>{at}{frame.weight != null && `, ${percent(frame.weight)} of the score`}</span>
      {frame.weight != null && <span className="result-track" aria-hidden="true"><span className="result-fill result-fill-0" style={{ width: `${100 * frame.weight}%` }} /></span>}
    </li>
  );
}

function ClipRow({ clip }: { clip: Clip }) {
  const top = topFrame(clip.frames);
  const head = [clip.label, clip.score != null && `chance ${percent(clip.score)}`].filter(Boolean).join(', ');
  return (
    <section className="clip" aria-label={`Clip ${clip.key}`}>
      <h4><span className="saliency-key">{clip.key}</span>{head && <span className="muted"> {head}</span>}</h4>
      {top && <p className="muted">{`The frame at ${clock(top.atSeconds)} drove the score most.`}</p>}
      <ol className="clip-frames">{clip.frames.map((f) => <Frame key={f.atSeconds} clip={clip.key} frame={f} top={f === top} />)}</ol>
    </section>
  );
}

/** ClipFrames shows up to six scored video clips with the frames that drove each score. */
export function ClipFrames({ clips }: { clips: Clip[] }) {
  const shown = clips.slice(0, MAX).filter((c) => c.frames.length > 0);
  if (shown.length === 0) return null;
  return <div className="clips">{shown.map((c) => <ClipRow key={c.key} clip={c} />)}</div>;
}
