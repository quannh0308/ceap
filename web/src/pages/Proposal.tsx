import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { unitQuery } from '../lib/unit';
import { useApi } from '../api/context';
import { useSignedIn } from '../api/queries';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { Button } from '../ui/Button';
import { useSnackbar } from '../ui/Snackbar';

export type Proposal = components['schemas']['Proposal'];

export function useProposals(unit?: string) {
  const api = useApi();
  return useQuery({ queryKey: ['proposals', unit ?? ''], queryFn: async () => readData(await api.GET('/proposals', { params: { query: unitQuery(unit) } })), enabled: useSignedIn(), refetchInterval: 60_000 });
}

export function findProposal(proposals: Proposal[], key: string): Proposal | undefined {
  return proposals.find((p) => p.itemId === key && (p.status === 'open' || p.status === 'analysing'));
}

function useDecision(itemId: string) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async (decision: 'accept' | 'dismiss') => readData(await api.POST('/proposals/{itemId}/decision', { params: { path: { itemId } }, body: { decision } })),
    onSuccess: (p) => { snack(p.status === 'accepted' ? 'Accepted. Make the change on the page that opened.' : 'Dismissed.'); void client.invalidateQueries({ queryKey: ['proposals'] }); },
  });
}

export function ProposalCard({ proposal, to }: { proposal: Proposal; to: string }) {
  const decide = useDecision(proposal.itemId);
  const navigate = useNavigate();
  if (proposal.status === 'analysing') return <p className="proposal muted">The operations agent is looking at this.</p>;
  const accept = () => decide.mutate('accept', { onSuccess: () => navigate(to) });
  return (
    <div className="proposal" role="group" aria-label={`Agent proposal for ${proposal.subject}`}>
      <p><strong>The agent found:</strong> {proposal.what} {proposal.why}</p>
      <p><strong>Suggested change:</strong> {proposal.change} {proposal.effect && <span className="muted">Expected effect: {proposal.effect}</span>}</p>
      <p className="muted">
        Confidence {proposal.confidence}. {proposal.evidence.filter((e) => e.startsWith('/')).map((e) => <Link key={e} to={e} className="proposal-link">{e}</Link>)}
      </p>
      <div className="proposal-actions">
        <Button variant="tonal" icon="check" disabled={decide.isPending} onClick={accept}>Accept</Button>
        <Button variant="text" disabled={decide.isPending} onClick={() => decide.mutate('dismiss')}>Dismiss</Button>
      </div>
    </div>
  );
}
