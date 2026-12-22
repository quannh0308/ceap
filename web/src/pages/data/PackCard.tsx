import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { Button } from '../../ui/Button';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem } from '../../ui/Surfaces';
import { describePack } from './canAnswerWords';
import { useWrittenBrief } from './WrittenBrief';

const QUIET_PACKS = new Set(['general', 'shop']);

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

function packName(id: string): string {
  return id.split('@')[0];
}

function OfferCard({ offers, run, pending }: { offers: { pack: string; reason: string }[]; run: (pack: string) => void; pending: boolean }) {
  return (
    <Card title="How CEAP reads this data" label="Role pack">
      <p>No pack fits this data clearly, so CEAP reads it with the general pack. The closest packs:</p>
      <ul>{offers.map((o) => <li key={o.pack}>{describePack(o.pack)}: {o.reason}.</li>)}</ul>
      {offers.map((o) => <Button key={o.pack} variant="tonal" icon="check" disabled={pending} onClick={() => run(o.pack)}>Use the {describePack(o.pack)} pack</Button>)}
    </Card>
  );
}

/** generalWords says how CEAP reads data no role pack fits: as the kind of data the brief named, when it named one. */
export function generalWords(domain?: { state: string; title?: string }): string {
  const kind = domain && (domain.state === 'picked' || domain.state === 'owner') ? domain.title : undefined;
  if (kind) return `CEAP reads this data as ${kind}. No ready-made question set fits it yet, so it asks general questions.`;
  return "No ready-made question set fits this data's columns, so CEAP asks general questions.";
}

function GeneralCard({ id }: { id: string }) {
  const domain = useWrittenBrief(id).data?.analysed.domain;
  return (
    <Card title="How CEAP reads this data" label="Role pack">
      <p>{generalWords(domain)}</p>
    </Card>
  );
}

type FamilyPacks = NonNullable<ReturnType<typeof useFamilyPacks>['data']>;

function SuggestedPack({ id, packs, run, pending }: { id: string; packs: FamilyPacks; run: (pack: string) => void; pending: boolean }) {
  const suggestion = packs.suggestion!;
  const inUse = packs.packs.includes(suggestion.pack);
  const name = describePack(suggestion.pack);
  const label = inUse ? `Confirm the ${name} pack` : `Use the ${name} pack`;
  let text = <p>This looks like {name} data: {suggestion.reason}. Use the pack so CEAP uses its words and outcomes.</p>;
  if (inUse && packs.confirmed) text = <p>CEAP reads this data with the {name} pack: {suggestion.reason}. <Link to={`/data/${id}/brain`}>See the outcomes the {name} pack adds</Link>.</p>;
  else if (inUse) text = <p>CEAP reads this data with the {name} pack, from the data itself: {suggestion.reason}. Confirm it to keep it.</p>;
  return (
    <Card title="How CEAP reads this data" label="Role pack">
      {text}
      {!packs.confirmed && <Button variant="filled" icon="check" disabled={pending} onClick={() => run(suggestion.pack)}>{label}</Button>}
    </Card>
  );
}

export function PackCard({ id }: { id: string }) {
  const packs = useFamilyPacks(id).data;
  const confirm = useConfirmPack(id);
  const notify = useSnackbar();
  const run = (pack: string) => confirm.mutate(pack, {
    onSuccess: () => notify(`${describePack(pack)} pack confirmed. CEAP reads the roles and questions again.`),
    onError: (e) => notify(`Could not confirm: ${describeProblem(e)}`),
  });
  if (!packs) return null;
  if (!packs.suggestion) return <NoSuggestion id={id} packs={packs} run={run} pending={confirm.isPending} />;
  if (QUIET_PACKS.has(packName(packs.suggestion.pack))) return null;
  return <SuggestedPack id={id} packs={packs} run={run} pending={confirm.isPending} />;
}

function NoSuggestion({ id, packs, run, pending }: { id: string; packs: FamilyPacks; run: (pack: string) => void; pending: boolean }) {
  if (packs.confirmed) return null;
  const offers = packs.offers ?? [];
  if (offers.length > 0) return <OfferCard offers={offers} run={run} pending={pending} />;
  return packs.closest ? <GeneralCard id={id} /> : null;
}
