import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import type { components } from '../../api/schema';
import { Chip } from '../../ui/Chip';
import { Card } from '../../ui/Surfaces';
import { resolveLink } from '../work/flowWords';
import { plainWords } from '../../lib/plainWords';

export type ModelFindings = components['schemas']['ModelFindings'];

/** REPLACED_STATEMENTS are the story statements the card repeats: the places sentence and the busiest hour sentence. */
export const REPLACED_STATEMENTS = ['places', 'busy_hours'];

export const MAX_FINDINGS = 4;

/** useModelFindings reads what the models found; a stage that has not built the finders yet reads as no findings. */
export function useModelFindings(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['model-findings', id],
    queryFn: async (): Promise<ModelFindings> => {
      const res = await api.GET('/families/{id}/findings', { params: { path: { id } } });
      return res.data ?? { id, items: [], skipped: [] };
    },
    enabled: id !== '',
    retry: false,
  });
}

/** FindingsCard is the Summary card "What the models found": at most four sentences, each with a chip and its evidence. */
export function FindingsCard({ id, findings, hide = [] }: { id: string; findings?: ModelFindings; hide?: string[] }) {
  const items = (findings?.items ?? []).filter((f) => !hide.includes(f.finder)).slice(0, MAX_FINDINGS);
  if (items.length === 0) return null;
  return (
    <Card title="What the models found" label="What the models found" id="model-findings">
      <ul className="plain-list">
        {items.map((f) => (
          <li key={`${f.finder}-${f.text}`} className="finding-item">
            <span>{plainWords(f.text)}</span>
            <Chip tone={f.judge?.passed === false ? 'warning' : 'neutral'}>{f.chip}</Chip>
            <Link to={resolveLink(id, f.link) ?? `/data/${id}`}>Evidence</Link>
          </li>
        ))}
      </ul>
    </Card>
  );
}
