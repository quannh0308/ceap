import { useQueries, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { runsQuery, sortRuns, useApps, useDatasets, type ExecutorConfig, type RunSummary } from '../api/queries';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { count } from '../lib/format';
import { label, readableName } from '../lib/words';
import { Icon } from '../ui/Icon';
import { useSharedWithMe } from '../lib/shared';
import { isTestCopy } from '../lib/testData';
import { useUnit } from '../lib/unit';
import { SOON_MS, useSoon } from '../lib/soon';
import { findProposal, ProposalCard, useProposals } from './Proposal';
import { HOME_READ_MS, pickHomeIds, useHomeReads } from './work/homeReads';

type DatasetSummary = components['schemas']['DatasetSummary'];
type AppSummary = components['schemas']['AppSummary'];

export interface AttentionItem {
  key: string;
  text: string;
  to: string;
  chore?: string;
}

export function findRunItems(id: string, runs: RunSummary[]): AttentionItem[] {
  const latest = sortRuns(runs)[0];
  if (!latest) return [];
  const kind = label(latest.mode).toLowerCase();
  if (latest.status === 'awaiting_approval') return [{ key: `run-${latest.runId}`, text: `A ${kind} of ${readableName(id)} waits for approval`, to: `/runs/${latest.runId}` }];
  if (latest.status === 'failed') return [{ key: `run-${latest.runId}`, text: `The latest ${kind} of ${readableName(id)} failed`, to: `/runs/${latest.runId}` }];
  if (latest.status === 'partially_succeeded') return [{ key: `run-${latest.runId}`, text: `Some actions of the latest ${kind} of ${readableName(id)} failed`, to: `/runs/${latest.runId}` }];
  return [];
}

export function findDatasetItems(datasets: DatasetSummary[]): AttentionItem[] {
  return datasets.flatMap((d) => {
    if (d.status === 'FAILED') return [{ key: `ds-${d.id}`, text: `Loading ${readableName(d.id)} failed`, to: `/data/${d.id}` }];
    if (d.status === 'READY' && d.confirmed === false) return [{ key: `ds-${d.id}`, text: `${readableName(d.id)} needs its columns confirmed`, to: `/data/${d.id}?tab=columns` }];
    return [];
  });
}

type Insights = components['schemas']['DatasetInsights'];

export function findGrowthItems(insights: Insights[]): AttentionItem[] {
  return insights.flatMap((i) => i.findings.filter((f) => f.previous != null && f.previous > 0 && f.failing > f.previous * 1.5).map((f) => ({
    key: `grow-${i.id}-${f.checkId}`,
    text: `${readableName(i.id)}: ${f.sentence ?? f.explain} That is up from ${count(f.previous ?? 0)} in the previous version.`,
    to: `/data/${i.id}`,
  })));
}

type SlowPage = components['schemas']['SlowPage'];

const PAGE_WORDS: Record<string, string> = { home: 'Home', data: 'Data', programs: 'Programs', reports: 'Reports', models: 'Models', apps: 'Apps', settings: 'Settings', audit: 'Audit' };

/** STORED_READS are the API reads served from a stored record that the API times itself, each with its budget in seconds. */
const STORED_READS: Record<string, { words: string; budget: number; to: string }> = {
  'models-read': { words: 'Models list read', budget: 1.5, to: '/models' },
};

/** findSlowPageItems are the pages outside any family that loaded slowly this week: CEAP's own to fix. */
export function findSlowPageItems(pages: SlowPage[]): AttentionItem[] {
  return pages.map((p) => {
    const at = new Date(p.at);
    const when = `${at.getUTCDate()} ${at.toLocaleString('en-GB', { month: 'short', timeZone: 'UTC' })} ${String(at.getUTCHours()).padStart(2, '0')}:${String(at.getUTCMinutes()).padStart(2, '0')} UTC`;
    const read = STORED_READS[p.page];
    if (read) {
      return { key: `slow-${p.page}`, text: `The ${read.words} took ${(p.ms / 1000).toFixed(1)} s on ${when}, over the ${read.budget} s a stored read may take: CEAP's to fix.`, to: read.to };
    }
    const name = PAGE_WORDS[p.page] ?? p.page;
    return { key: `slow-${p.page}`, text: `The ${name} page took ${(p.ms / 1000).toFixed(1)} s to load on ${when}, over the 5 s a page may take: CEAP's to fix.`, to: p.page === 'home' ? '/' : `/${p.page}` };
  });
}

/** useSlowPageItems reads the slow pages from the side menu's one wide read, which the layout already made. */
function useSlowPageItems(): AttentionItem[] {
  const api = useApi();
  const badges = useQuery({ queryKey: ['badges', useUnit() ?? ''], enabled: false, queryFn: async () => readData(await api.GET('/badges')) });
  return findSlowPageItems(badges.data?.slowPages ?? []);
}

type DataNeeds = components['schemas']['DataNeeds'];

const STALE_DAYS = 30;

export function findStaleRequestItems(lists: DataNeeds[], now: number): AttentionItem[] {
  const cutoff = now - STALE_DAYS * 86_400_000;
  const stale = lists.flatMap((l) => l.needs.filter((n) => n.request?.status === 'open' && Date.parse(n.request.sentAt) < cutoff).map(() => l.id));
  if (stale.length === 0) return [];
  const first = stale[0];
  const what = stale.length === 1 ? 'One data request has' : `${count(stale.length)} data requests have`;
  return [{ key: 'stale-requests', text: `${what} waited for the data owner for more than ${STALE_DAYS} days`, to: `/data/${first}` }];
}

export function listTurnedOff(config: ExecutorConfig): string[] {
  const asks = Object.entries(config.ask?.channels ?? {}).filter(([, c]) => !c.enabled).map(([name]) => label(name));
  const others = (['hold', 'fix', 'route'] as const).filter((kind) => config[kind] && !config[kind]?.enabled).map(label);
  return [...asks, ...others];
}

export function findConnectionItems(id: string, config: ExecutorConfig): AttentionItem[] {
  const off = listTurnedOff(config);
  if (off.length === 0) return [];
  return [{ key: `conn-${id}`, text: `${readableName(id)}: ${off.join(', ')} is turned off because its test failed`, to: `/programs/${id}?tab=setup` }];
}

export function findAppItems(apps: AppSummary[]): AttentionItem[] {
  return apps.filter((a) => /FAILED/.test(a.installed?.stackStatus ?? '')).map((a) => ({ key: `app-${a.id}`, text: `Installing ${readableName(a.id)} failed`, to: `/apps/${a.id}` }));
}

function useAttention(ids: string[]): { items: AttentionItem[]; checking: boolean } {
  const api = useApi();
  const datasets = useDatasets(useUnit());
  const shared = useSharedWithMe();
  const apps = useApps();
  const mine = (datasets.data?.items ?? []).filter((d) => !shared.has(d.id) && !isTestCopy(d.id));
  const homeReads = useHomeReads();
  const { ready, grown: all } = pickHomeIds(mine, [], shared);
  const grown = all.filter((id) => !homeReads.steady.has(id));
  const later = useSoon(SOON_MS * 2);
  const soon = homeReads.active ? !homeReads.waiting : later;
  const insights = useQueries({ queries: grown.map((id) => ({ queryKey: ['insights', id], enabled: soon, staleTime: HOME_READ_MS, queryFn: async () => readData(await api.GET('/datasets/{id}/insights', { params: { path: { id } } })) })) });
  const needs = useQueries({ queries: ready.map((id) => ({ queryKey: ['needs', id], enabled: soon, staleTime: HOME_READ_MS, queryFn: async () => readData(await api.GET('/datasets/{id}/needs', { params: { path: { id } } })) })) });
  const runs = useQueries({ queries: ids.map((id) => runsQuery(api, id)) });
  const configs = useQueries({ queries: ids.map((id) => ({ queryKey: ['program-actions', id], queryFn: async () => readData(await api.GET('/programs/{id}/actions', { params: { path: { id } } })) })) });
  const slow = useSlowPageItems();
  const checking = !soon || [datasets, apps, ...insights, ...needs, ...runs, ...configs].some((q) => q.isLoading);
  const items = [
    ...ids.flatMap((id, i) => findRunItems(id, runs[i].data?.items ?? [])),
    ...findDatasetItems(mine),
    ...findGrowthItems(insights.flatMap((d) => (d.data ? [d.data] : []))),
    ...findStaleRequestItems(needs.flatMap((d) => (d.data ? [d.data] : [])), Date.now()),
    ...ids.flatMap((id, i) => (configs[i].data ? findConnectionItems(id, configs[i].data) : [])),
    ...findAppItems(apps.data?.items ?? []),
    ...slow,
  ];
  return { items, checking };
}

function Nothing({ checking }: { checking: boolean }) {
  return checking ? <p className="muted">Checking what needs you…</p> : <p className="muted"><Icon name="check" size={18} /> Nothing needs you right now.</p>;
}

export function Attention({ programIds, more = [] }: { programIds: string[]; more?: AttentionItem[] }) {
  const found = useAttention(programIds);
  const items = [...found.items, ...more];
  const proposals = useProposals();
  const paused = proposals.data?.paused ?? false;
  if (items.length === 0) return <Nothing checking={found.checking} />;
  return (
    <section aria-labelledby="needs-you">
      <h2 id="needs-you">{`Needs you (${items.length}${found.checking ? ' so far' : ''})`}</h2>
      {found.checking && <p className="muted">Still checking the rest of your data…</p>}
      {paused && <p className="muted">The agent is paused for today: its daily budget is used up. New items wait for you.</p>}
      <ul className="list-items">
        {items.map((item) => {
          const proposal = findProposal(proposals.data?.items ?? [], item.key);
          return (
            <li key={item.key}>
              <Link to={item.to} className="list-item">
                <span className="attention"><Icon name="error" /></span>
                <span className="list-item-text">{item.text}</span>
                <Icon name="chevron" />
              </Link>
              {proposal && <ProposalCard proposal={proposal} to={item.to} />}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
