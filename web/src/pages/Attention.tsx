import { useQueries } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { runsQuery, sortRuns, useAlarms, useApps, useDatasets, type ExecutorConfig, type RunSummary } from '../api/queries';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { count } from '../lib/format';
import { label, readableName } from '../lib/words';
import { Icon } from '../ui/Icon';
import { useSharedWithMe } from '../lib/shared';
import { isTestCopy } from '../lib/testData';
import { useUnit } from '../lib/unit';
import { findProposal, ProposalCard, useProposals } from './Proposal';

type Dataset = components['schemas']['Dataset'];
type AppSummary = components['schemas']['AppSummary'];
type Alarm = components['schemas']['Alarm'];

export interface AttentionItem {
  key: string;
  text: string;
  to: string;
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

export function findDatasetItems(datasets: Dataset[]): AttentionItem[] {
  return datasets.flatMap((d) => {
    if (d.status === 'FAILED') return [{ key: `ds-${d.id}`, text: `Loading ${readableName(d.id)} failed`, to: `/data/${d.id}` }];
    if (d.status === 'READY' && d.schema.status !== 'CONFIRMED') return [{ key: `ds-${d.id}`, text: `${readableName(d.id)} needs its columns confirmed`, to: `/data/${d.id}?tab=columns` }];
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

export function findAlarmItems(alarms: Alarm[]): AttentionItem[] {
  return alarms.map((a) => ({ key: `alarm-${a.name}`, text: `Stage alarm: ${a.description}`, to: '/settings' }));
}

function useAttention(ids: string[]): { items: AttentionItem[]; checking: boolean } {
  const api = useApi();
  const datasets = useDatasets(useUnit());
  const shared = useSharedWithMe();
  const apps = useApps();
  const alarms = useAlarms();
  const ready = (datasets.data?.items ?? []).map((d) => d.id).filter((id) => !shared.has(id) && !isTestCopy(id));
  const details = useQueries({ queries: ready.map((id) => ({ queryKey: ['dataset', id], queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })) })) });
  const insights = useQueries({ queries: ready.map((id) => ({ queryKey: ['insights', id], queryFn: async () => readData(await api.GET('/datasets/{id}/insights', { params: { path: { id } } })) })) });
  const needs = useQueries({ queries: ready.map((id) => ({ queryKey: ['needs', id], queryFn: async () => readData(await api.GET('/datasets/{id}/needs', { params: { path: { id } } })) })) });
  const runs = useQueries({ queries: ids.map((id) => runsQuery(api, id)) });
  const configs = useQueries({ queries: ids.map((id) => ({ queryKey: ['program-actions', id], queryFn: async () => readData(await api.GET('/programs/{id}/actions', { params: { path: { id } } })) })) });
  const checking = [datasets, apps, alarms, ...details, ...insights, ...needs, ...runs, ...configs].some((q) => q.isLoading);
  const items = [
    ...findAlarmItems(alarms.data?.items ?? []),
    ...ids.flatMap((id, i) => findRunItems(id, runs[i].data?.items ?? [])),
    ...findDatasetItems(details.flatMap((d) => (d.data ? [d.data] : []))),
    ...findGrowthItems(insights.flatMap((d) => (d.data ? [d.data] : []))),
    ...findStaleRequestItems(needs.flatMap((d) => (d.data ? [d.data] : [])), Date.now()),
    ...ids.flatMap((id, i) => (configs[i].data ? findConnectionItems(id, configs[i].data) : [])),
    ...findAppItems(apps.data?.items ?? []),
  ];
  return { items, checking };
}

function Nothing({ checking }: { checking: boolean }) {
  return checking ? <p className="muted">Checking what needs you…</p> : <p className="muted"><Icon name="check" size={18} /> Nothing needs you right now.</p>;
}

export function Attention({ programIds, more = [] }: { programIds: string[]; more?: AttentionItem[] }) {
  const found = useAttention(programIds);
  const items = [...more, ...found.items];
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
