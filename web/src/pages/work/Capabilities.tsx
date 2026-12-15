import { Chip, type Tone } from '../../ui/Chip';
import { ErrorState, Skeleton } from '../../ui/Surfaces';
import { useCapabilities } from './queries';

const TONES: Record<string, Tone> = { built: 'success', partial: 'warning', missing: 'error' };
const WORDS: Record<string, string> = { built: 'Built', partial: 'Partly built', missing: 'Not built yet' };

export function CapabilityTable() {
  const caps = useCapabilities();
  if (caps.isPending) return <Skeleton lines={3} label="Reading what CEAP can do" />;
  if (caps.isError) return <ErrorState error={caps.error} onRetry={() => void caps.refetch()} />;
  return (
    <div className="table-scroll">
      <table className="data-table capability-table">
        <caption className="visually-hidden">What CEAP can do at each step</caption>
        <thead><tr><th scope="col">Step</th><th scope="col">What it does</th><th scope="col">CEAP has</th><th scope="col">Still planned</th></tr></thead>
        <tbody>
          {caps.data.items.map((c) => (
            <tr key={`${c.loop}-${c.number}`} className={`cap-${c.capability}`}>
              <th scope="row">Loop {c.loop}, {c.number} {c.name}</th>
              <td>{c.does}</td>
              <td><Chip tone={TONES[c.capability]}>{WORDS[c.capability]}</Chip></td>
              <td>{c.capability === 'built' ? '' : `${c.planned ?? ''}${c.milestone ? ` (milestone ${c.milestone})` : ''}`}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
