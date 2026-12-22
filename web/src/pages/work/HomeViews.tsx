import { nameCase } from '../../lib/words';
import { useQueries, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { SOON_MS, useSoon } from '../../lib/soon';
import { isTestCopy } from '../../lib/testData';
import { useApi } from '../../api/context';
import { useDatasets, useProgramList } from '../../api/queries';
import { readData } from '../../api/result';
import { count } from '../../lib/format';
import { Card, Skeleton } from '../../ui/Surfaces';
import type { AttentionItem } from '../Attention';
import { groupFamilies } from '../data/families';
import { useDataHome } from '../data/homeQueries';
import { PinnedValue } from './SourcePanel';
import { needsPerson, STATE_WORDS, type Pipeline } from './queries';
import { useMemos } from './docQueries';
import { useUnit } from '../../lib/unit';
import { HOME_READ_MS, useHomeReads } from './homeReads';
import { sharedWords, useSharedWithMe } from '../../lib/shared';
import { UnitRows } from '../org/UnitRows';
import { topInReach, useOrgTree } from '../org/orgQueries';

export type View = 'scientist' | 'leader';
const VIEW_KEY = 'ceap.viewAs';

export function readView(): View {
  return window.localStorage.getItem(VIEW_KEY) === 'leader' ? 'leader' : 'scientist';
}

export function saveView(v: View): void {
  window.localStorage.setItem(VIEW_KEY, v);
}

export function ViewAs({ view, onChange }: { view: View; onChange: (v: View) => void }) {
  return (
    <div className="segmented" role="group" aria-label="View as">
      <span className="segmented-label muted">View as</span>
      {(['scientist', 'leader'] as const).map((v) => (
        <button key={v} type="button" aria-pressed={view === v} className="segmented-item" onClick={() => onChange(v)}>{v === 'scientist' ? 'Scientist' : 'Leader'}</button>
      ))}
    </div>
  );
}

export function useFamilyMains(unit?: string): string[] {
  const datasets = useDatasets(unit).data?.items ?? [];
  const programs = useProgramList(unit).data?.items ?? [];
  const ready = datasets.filter((d) => d.status === 'READY' && d.confirmed !== false && !isTestCopy(d.id));
  return groupFamilies(ready, programs).flatMap((g) => (g.main ? [g.main] : g.members.map((m) => m.id)));
}

const CLEAN_STEP = 3;

export function stepItems(p: Pipeline): AttentionItem[] {
  return [...p.coldStart, ...p.production].filter(needsPerson).map((c) => {
    const chore = c.loop !== 2 && c.number === CLEAN_STEP;
    return {
      key: `step-${p.id}-${c.loop}-${c.number}`,
      text: `${p.name}, ${c.loop === 2 ? 'model health ' : ''}step ${c.number} ${c.name}${c.state === 'attention' ? '' : ` (${STATE_WORDS[c.state].toLowerCase()})`}: ${c.text}${c.next ? ` ${c.next}` : ''}`,
      to: chore ? `/data/${p.id}/quality` : `/data/${p.id}/pipeline`,
      ...(chore ? { chore: p.name } : {}),
    };
  });
}

/** groupChores folds the open quality issues of many datasets into one line, so Needs you leads with what only a person decides. */
export function groupChores(items: AttentionItem[]): AttentionItem[] {
  const chores = items.filter((i) => i.chore);
  if (chores.length < 2) return items;
  const names = chores.slice(0, 3).map((c) => c.chore);
  const rest = chores.length - names.length;
  const listed = rest > 0 ? `${names.join(', ')} and ${rest} more` : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
  const grouped = { key: 'chores-quality', text: `Quality issues are open on ${chores.length} datasets: ${listed}. Each one's Quality page lists the issues and who can fix them.`, to: '/data' };
  return [...items.filter((i) => !i.chore), grouped];
}

export function useStepItems(unit?: string): AttentionItem[] {
  const api = useApi();
  const shared = useSharedWithMe();
  const mains = useFamilyMains(unit).filter((id) => !shared.has(id));
  const { waiting } = useHomeReads();
  const pipelines = useQueries({
    queries: mains.map((id) => ({ queryKey: ['pipeline', id], enabled: !waiting, staleTime: HOME_READ_MS, queryFn: async () => readData(await api.GET('/families/{id}/pipeline', { params: { path: { id } } })) })),
  });
  return groupChores(pipelines.flatMap((q) => (q.data ? stepItems(q.data) : [])));
}

function openProposalsQuery(api: ReturnType<typeof useApi>, id: string, enabled: boolean) {
  return { queryKey: ['open-proposals', id], staleTime: 300_000, enabled, queryFn: async () => readData(await api.GET('/datasets/{id}/proposals', { params: { path: { id } } })) };
}

/** useOpenDataProposals counts the open proposals of every family; it reads them only when enabled, so a caller can
 * keep this read over every family out of a page's own load. done is true once every family's list is read. */
export function useOpenDataProposals(unit?: string, enabled = true): { count: number; done: boolean } {
  const api = useApi();
  const shared = useSharedWithMe();
  const homeReads = useHomeReads();
  const later = useSoon(SOON_MS * 2);
  const soon = (homeReads.active ? !homeReads.waiting : later) && enabled;
  const mains = useFamilyMains(unit).filter((id) => !shared.has(id));
  const lists = useQueries({
    queries: mains.map((id) => openProposalsQuery(api, id, soon)),
  });
  const count = lists.reduce((n, q) => n + (q.data?.proposals.filter((p) => p.state === 'open').length ?? 0), 0);
  return { count, done: mains.length > 0 && lists.every((q) => q.isSuccess) };
}

function MemosWaiting({ unit }: { unit?: string }) {
  const memos = (useMemos(unit).data?.items ?? []).filter((m) => m.state !== 'decided');
  if (memos.length === 0) return null;
  return (
    <Card title={`Memos waiting for you (${memos.length})`} variant="elevated">
      <ul className="plain-list">
        {memos.slice(0, 3).map((m) => <li key={m.id}><Link to={`/reports/memos/${m.id}`}><strong>{m.title}</strong></Link>{m.line && <span className="muted"> {m.line}</span>}</li>)}
      </ul>
    </Card>
  );
}

function OpenProposals({ id }: { id: string }) {
  const { waiting } = useHomeReads();
  const proposals = useQuery(openProposalsQuery(useApi(), id, !waiting)).data?.proposals ?? [];
  const open = proposals.filter((p) => p.state === 'open');
  if (open.length === 0) return <p className="muted">No proposal waits for a decision.</p>;
  return (
    <ul className="plain-list">
      {open.slice(0, 3).map((p) => <li key={p.goal}><Link to={`/data/${id}/proposals`}>{p.title}</Link></li>)}
      {open.length > 3 && <li className="muted">and {count(open.length - 3)} more</li>}
    </ul>
  );
}

function FamilyBrief({ id }: { id: string }) {
  const home = useDataHome(id);
  const grant = useSharedWithMe().get(id);
  if (home.isPending) return <Card><Skeleton lines={2} label="Reading the summary" /></Card>;
  if (!home.data) return null;
  const h = home.data;
  return (
    <Card title={nameCase(h.family.name)} variant="elevated">
      {grant && <p className="muted">{sharedWords(grant)}. It does not count in your unit's numbers.</p>}
      <p className="leader-meaning">{h.sentence}</p>
      <ul className="leader-numbers">
        {h.headline.slice(0, 4).map((n) => (
          <li key={n.label}>
            <span className="leader-number"><PinnedValue value={n.value} unit={n.unit ?? 'count'} pin={n.pin} label={n.label} /></span>
            <span className="muted">{n.unit === 'share' ? 'of records ' : ''}{n.label}</span>
          </li>
        ))}
      </ul>
      <h3 className="source-heading">Waiting for a decision</h3>
      <OpenProposals id={id} />
      <p><Link to={`/data/${id}`}>Open the summary</Link> · <Link to={`/data/${id}/pipeline`}>See how CEAP read it</Link></p>
    </Card>
  );
}

export function NoFamilies({ unit }: { unit?: string }) {
  const units = useOrgTree().data?.items ?? [];
  const picked = units.find((u) => u.id === unit && u.inReach) ?? topInReach(units)[0];
  if ((picked?.rollup?.datasets ?? 0) > 0) return <p className="muted">No dataset here is ready to read yet. Open Data to see where each one stands.</p>;
  return <p className="muted">No data yet. Add a dataset under Data.</p>;
}

export function LeaderHome() {
  const unit = useUnit();
  const mains = useFamilyMains(unit);
  if (mains.length === 0) return <><UnitRows unit={unit} /><NoFamilies unit={unit} /></>;
  return (
    <section aria-label="What your data says" className="leader-grid">
      <UnitRows unit={unit} />
      <MemosWaiting unit={unit} />
      {mains.map((id) => <FamilyBrief key={id} id={id} />)}
      <p className="muted">Click a number to see the SQL or job behind it. <Link to="/models">See every model</Link>.</p>
    </section>
  );
}
