import { duration } from '../../lib/format';
import { Chip, type Tone } from '../../ui/Chip';
import { Card, Fold } from '../../ui/Surfaces';
import { useTimeline, type Timeline } from './queries';

type Step = Timeline['steps'][number];

const TRIGGER_WORDS: Record<Step['trigger'], string> = {
  upload: 'Your upload', event: 'The step before it', schedule: 'The daily catch-up', sweep: 'The hourly sweep', person: 'A person', ceap: 'CEAP, on its own',
};

const STATE_WORDS: Record<Step['state'], string> = { done: 'Done', running: 'Running', waiting: 'Waits for a person', not_started: 'Not started', failed: 'Failed' };
const STATE_TONES: Record<Step['state'], Tone> = { done: 'success', running: 'primary', waiting: 'warning', not_started: 'neutral', failed: 'error' };
const TIMELINE_TONES: Record<Timeline['state'], Tone> = { understood: 'success', working: 'primary', waiting: 'warning', failed: 'error' };
const TIMELINE_WORDS: Record<Timeline['state'], string> = { understood: 'Understood', working: 'Working', waiting: 'Waits for a person', failed: 'Stopped' };

/** describeTook is how long a step took, or has run so far; a step that waits has no time yet. */
export function describeTook(s: Step): string {
  if (s.state === 'waiting' || s.state === 'not_started') return '';
  if (s.state === 'running') return `${duration(s.seconds)} so far`;
  return s.seconds === 0 ? 'at once' : duration(s.seconds);
}

/** TimelineCard says how long CEAP took on its own from the upload to the written brief, and each step's time. */
export function TimelineCard({ id }: { id: string }) {
  const timeline = useTimeline(id);
  const t = timeline.data;
  if (!t) return null;
  return (
    <Card title="From upload to understood">
      <p className="timeline-words">{t.words}</p>
      <div className="chip-row"><Chip tone={TIMELINE_TONES[t.state]}>{TIMELINE_WORDS[t.state]}</Chip></div>
      {t.failure ? <p className="timeline-failure">{t.failure}</p> : null}
      <Fold title={`Each step of version ${t.version}`}>
        <table className="load-steps">
          <thead><tr><th scope="col">Step</th><th scope="col">Started by</th><th scope="col">Took</th><th scope="col">State</th></tr></thead>
          <tbody>
            {t.steps.map((s) => (
              <tr key={s.step}>
                <th scope="row">{s.name}</th>
                <td>{TRIGGER_WORDS[s.trigger]}</td>
                <td>{describeTook(s)}</td>
                <td><Chip tone={STATE_TONES[s.state]}>{STATE_WORDS[s.state]}</Chip></td>
              </tr>
            ))}
          </tbody>
        </table>
      </Fold>
    </Card>
  );
}
