import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { Button } from '../../ui/Button';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem } from '../../ui/Surfaces';
import { describePack } from './canAnswerWords';

const DEFAULT_PACKS = new Set(['general@1.0.0', 'shop@1.0.0']);

const REFRESHED = ['data-home', 'data-actions', 'data-brain', 'family-packs', 'data-products', 'data-customers'];

export function useFamilyPacks(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['family-packs', id], queryFn: async () => readData(await api.GET('/families/{id}/packs', { params: { path: { id } } })) });
}

function useConfirmPack(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (pack: string) => readData(await api.PUT('/families/{id}/packs', { params: { path: { id } }, body: { packs: [pack] } })),
    onSuccess: () => Promise.all(REFRESHED.map((key) => client.invalidateQueries({ queryKey: [key, id] }))),
  });
}

export function PackCard({ id }: { id: string }) {
  const packs = useFamilyPacks(id).data;
  const confirm = useConfirmPack(id);
  const notify = useSnackbar();
  const suggestion = packs?.suggestion;
  if (!packs || !suggestion || DEFAULT_PACKS.has(suggestion.pack)) return null;
  const active = packs.confirmed && packs.packs.includes(suggestion.pack);
  const name = describePack(suggestion.pack);
  const run = () => confirm.mutate(suggestion.pack, {
    onSuccess: () => notify(`${name} pack confirmed. CEAP reads the roles and questions again.`),
    onError: (e) => notify(`Could not confirm: ${describeProblem(e)}`),
  });
  return (
    <Card title="How CEAP reads this data" label="Role pack">
      {active
        ? <p>CEAP reads this data with the {name} pack: {suggestion.reason}. <Link to={`/data/${id}/brain`}>See the outcomes the {name} pack adds</Link>.</p>
        : <p>This looks like {name} data: {suggestion.reason}. Confirm the pack so CEAP uses its words and outcomes.</p>}
      {!active && <Button variant="filled" icon="check" disabled={confirm.isPending} onClick={run}>Use the {name} pack</Button>}
    </Card>
  );
}
