import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { plainWords } from '../../lib/plainWords';
import { Chip, type Tone } from '../../ui/Chip';
import { READINESS_WORDS, type FamilyQuestions } from './AskedQuestions';

type Proposal = components['schemas']['EnrichmentProposal'];

const STATUS_WORDS: Record<string, string> = { proposed: 'Proposed', loading: 'Loading', loaded: 'Loaded and joined', failed: 'Load failed' };
const STATUS_TONE: Record<string, Tone> = { proposed: 'warning', loading: 'neutral', loaded: 'success', failed: 'error' };

/** licenseText shows a terms page link as a link and a named license or "public domain" as text. */
function LicenseText({ license }: { license: string }) {
  if (license.startsWith('https://')) return <a href={license} target="_blank" rel="noreferrer">{license}</a>;
  return <>{license}</>;
}

function useLoad(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (source: string) => readData(await api.POST('/datasets/{id}/enrichments/{source}', { params: { path: { id, source } } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['asked', id] }),
  });
}

/** importOf is the dataset and version an import source loads into, when it is loading. */
function importOf(p: Proposal): { dataset: string; version: number; on: boolean } {
  const dataset = p.dataset ?? '';
  const version = p.version ?? 0;
  return { dataset, version, on: p.status === 'loading' && dataset !== '' && version > 0 };
}

/** CopyStep shows the copy estimate of an import source and starts the copy once a person reads it. */
function CopyStep({ id, p }: { id: string; p: Proposal }) {
  const api = useApi();
  const client = useQueryClient();
  const { dataset, version, on } = importOf(p);
  const imp = useQuery({
    queryKey: ['import', dataset, version],
    enabled: on,
    queryFn: async () => readData(await api.GET('/datasets/{id}/imports/{version}', { params: { path: { id: dataset, version } } })),
    refetchInterval: (q) => (q.state.data?.status === 'LISTING' ? 3000 : false),
  });
  const start = useMutation({
    mutationFn: async (estimateId: string) => readData(await api.POST('/datasets/{id}/imports/{version}/start', { params: { path: { id: dataset, version } }, body: { estimateId } })),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['import', dataset, version] });
      void client.invalidateQueries({ queryKey: ['asked', id] });
    },
  });
  if (!on || !imp.data) return null;
  const e = imp.data.estimate;
  if (imp.data.status !== 'ESTIMATED' || !e) return <p className="muted">Import of {dataset} version {version}: {imp.data.status.toLowerCase()}.</p>;
  return (
    <p className="muted">
      Copy estimate: {e.objects} files, {(e.bytes / 1e6).toFixed(1)} MB, {e.usd.toFixed(4)} USD for the copy.{' '}
      <Button variant="tonal" disabled={start.isPending} onClick={() => start.mutate(e.id)}>Start the copy</Button>
    </p>
  );
}

/** loadCost writes a load estimate in USD; under a cent reads as under 0.01 USD. */
export function loadCost(usd: number): string {
  return usd < 0.01 ? 'under 0.01 USD' : `about ${usd.toFixed(2)} USD`;
}

function Facts({ p }: { p: Proposal }) {
  const s = p.source;
  const range = s.from && s.to ? `${s.from} to ${s.to}` : 'no dates; the same for every month';
  const rows = p.rows ? `; ${p.rows.toLocaleString('en-US')} rows loaded` : '';
  return (
    <dl className="enrich-facts">
      <dt>License</dt><dd><LicenseText license={s.license} /></dd>
      {s.terms && <><dt>Terms</dt><dd><a href={s.terms} target="_blank" rel="noreferrer">{s.terms}</a></dd></>}
      <dt>Join key</dt><dd>{s.key}</dd>
      <dt>Covers</dt><dd>{range}</dd>
      <dt>Size</dt><dd>{s.size}{rows}</dd>
      <dt>Refresh</dt><dd>{s.refresh}</dd>
      <dt>Cost</dt><dd>{loadCost(s.costUsd)} to load (estimate)</dd>
    </dl>
  );
}

function ProposalCard({ id, p }: { id: string; p: Proposal }) {
  const load = useLoad(id);
  const s = p.source;
  const overlap = p.overlapFrom ? `, ${p.overlapFrom} to ${p.overlapTo}` : '';
  const canLoad = p.status === 'proposed' || p.status === 'failed';
  return (
    <li className="asked-card enrich-card">
      <div className="asked-head">
        <strong className="asked-text">{s.title}</strong>
      </div>
      <div className="chip-row">
        <Chip tone={STATUS_TONE[p.status] ?? 'neutral'} title="Load state">{STATUS_WORDS[p.status] ?? p.status}</Chip>
        <span className="muted">{p.overlapMonths} months overlap{overlap}</span>
      </div>
      <ul aria-label="Questions it unlocks">
        {p.unlocks.map((u) => (
          <li key={u.questionId}>Question {u.rank}: {u.text} ({READINESS_WORDS[u.from] ?? u.from} to {READINESS_WORDS[u.to] ?? u.to})</li>
        ))}
      </ul>
      <Facts p={p} />
      {p.reason && <p className="muted">{p.reason}</p>}
      {canLoad && (
        <Button variant="tonal" icon="add" disabled={load.isPending} onClick={() => load.mutate(s.id)}>Load {plainWords(s.id)}</Button>
      )}
      {load.isError && <p role="alert">The load did not start: {String(load.error)}</p>}
      <CopyStep id={id} p={p} />
    </li>
  );
}

/** EnrichmentProposals lists the outside sources a ranked question needs, with the license, the months they overlap,
 * the questions each one unlocks and its load state, then the need check of every known source. */
export function EnrichmentProposals({ id, data }: { id: string; data: FamilyQuestions }) {
  const proposals = data.enrichments ?? [];
  const checks = data.checks ?? [];
  if (proposals.length === 0 && checks.length === 0) return null;
  return (
    <section aria-label="Outside data CEAP proposes">
      <h3 className="action-group-title">Outside data CEAP proposes</h3>
      <p className="muted">CEAP proposes a source only when a ranked question needs it and the source raises that question&rsquo;s readiness.</p>
      <ol className="asked-list">
        {proposals.map((p) => <ProposalCard key={p.source.id} id={id} p={p} />)}
      </ol>
      {checks.length > 0 && (
        <details className="story-sql">
          <summary>Does this data need each source?</summary>
          <ul>{checks.map((c) => <li key={c.source}><strong>{c.source}</strong>: {c.needed ? 'needed' : 'not needed'}; {c.reason}.</li>)}</ul>
        </details>
      )}
    </section>
  );
}
