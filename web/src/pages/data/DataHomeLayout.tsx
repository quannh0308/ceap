import { Link, Navigate, NavLink, Outlet, useLocation, useNavigate, useParams } from 'react-router-dom';
import { FamilyOwners, OwnerLine } from '../../components/OwnerLine';
import { sharedWords, useSharedWithMe } from '../../lib/shared';
import { useDataset, useDatasets, useProgramList } from '../../api/queries';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { familyName, nameCase, readableName } from '../../lib/words';
import { isLeftover, isTestCopy } from '../../lib/testData';
import { useSoon } from '../../lib/soon';
import { Icon } from '../../ui/Icon';
import { Banner, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { LinkButton } from '../../ui/Button';
import { CONFIRM_FIRST } from './NotReady';
import { findFamily, groupFamilies, listPlaces } from './families';
import { listWaiting } from '../work/flowWords';
import { needsPerson, type Flows, type Pipeline, type StepCard } from '../work/queries';
import { usePageTiming } from './pageTiming';
import { useDataHome, useNav, type DataHome, type SuggestedAction } from './homeQueries';

interface Section {
  path: string;
  label: string;
  count?: string;
  sub?: boolean;
}

const OLD_TABS: Record<string, string> = { columns: 'details/columns', checks: 'quality', overview: '' };

function plural(n: number, word: string): string {
  return `${count(n)} ${n === 1 ? word : `${word}s`}`;
}

export function countActions(list: SuggestedAction[] | null | undefined, business = 0): string | undefined {
  const actions = list ?? [];
  const running = actions.filter((a) => a.state === 'running').length;
  if (running > 0) return `${count(running)} running`;
  const all = actions.length + business;
  return all > 0 ? count(all) : undefined;
}

type Tally = components['schemas']['ActionTally'];

/** countTally is the Actions badge from the one tally every page reads: what runs, else every action counted. */
export function countTally(t: Tally): string | undefined {
  if (t.running > 0) return `${count(t.running)} running`;
  const all = t.accepted + t.testing + t.waiting + t.person + t.running + t.blocked;
  return all > 0 ? count(all) : undefined;
}

export const MAX_OTHERS = 5;

type Issue = DataHome['quality']['issues'][number];

/** isOwnProblem is a problem in CEAP itself (a recipe, an idea, a page or a check), not in the data: CEAP fixes it and
 * it counts no rows of a table. Owners never see these; Engineer view lists them apart. */
export function isOwnProblem(issue: Issue): boolean {
  return issue.fixBy === 'ceap' && issue.of === undefined;
}

/** dataIssues are the issues in the data itself, the ones an owner acts on. */
export function dataIssues(issues: Issue[]): Issue[] {
  return issues.filter((i) => !isOwnProblem(i));
}

/** countDataIssues is the number of open data issues, by the one count the side menu and the Quality page both show. */
export function countDataIssues(home?: Pick<DataHome, 'quality'>): number {
  return home?.quality.total ?? dataIssues(home?.quality.issues ?? []).filter((i) => !i.expected).length;
}

function countIssues(home?: DataHome): string | undefined {
  const issues = countDataIssues(home);
  return issues > 0 ? plural(issues, 'data issue') : undefined;
}

/** waitsForPerson is a start step a person must act on: one that ran and only has open quality issues does not wait, as Quality counts those, and one CEAP starts itself waits on CEAP. */
function waitsForPerson(card: StepCard): boolean {
  if (card.state === 'failed') return true;
  const startsItself = card.runs !== undefined && card.runs.starts !== 'person' && card.runs.starts !== 'not_run';
  return needsPerson(card) && !card.runs?.last && !startsItself;
}

export function countSteps(p?: Pipeline, flows?: Flows): string | undefined {
  const cold = p ? p.coldStart.filter(waitsForPerson).map((s) => ({ name: s.name, link: s.link ?? undefined })) : [];
  const seen = new Set<string>();
  const waiting = [...listWaiting(flows?.flows ?? []), ...cold].filter((s) => {
    const key = s.link ?? s.name;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  if (waiting.length === 0) return undefined;
  const names = waiting.map((s) => s.name).join(', ');
  return waiting.length === 1 ? `Needs you: ${names}` : `${count(waiting.length)} need you: ${names}`;
}

export function hidePages(sections: Section[], pages?: DataHome['pages']): Section[] {
  return sections.filter((s) => (s.path !== 'products' || pages?.products) && (s.path !== 'customers' || pages?.customers));
}

function useSections(id: string): Section[] {
  const nav = useNav(id, useSoon()).data ?? { id };
  const home = useDataHome(id).data;
  return hidePages([
    { path: 'pipeline', label: 'Pipeline', count: nav.pipeline },
    { path: 'proposals', label: 'Proposals', count: nav.proposals },
    { path: 'brief', label: 'Your notes', count: nav.brief },
    { path: '', label: 'Summary' },
    { path: 'products', label: 'Products', count: nav.products },
    { path: 'customers', label: 'Customers', count: nav.customers },
    { path: 'quality', label: 'Quality', count: countIssues(home) },
    { path: 'actions', label: 'Actions', count: nav.actions },
    { path: 'brain', label: 'What CEAP learned', count: nav.brain },
    { path: 'recipes', label: 'Model recipes' },
    { path: 'details/tables', label: 'Tables and links', sub: true },
    { path: 'details/columns', label: 'Columns and checks', sub: true },
    { path: 'details/adds', label: 'Columns CEAP adds', sub: true },
  ], home?.pages);
}

interface MenuData {
  tables: string[];
  others: { id: string; label: string }[];
  all: number;
}

function useMenuData(id: string): MenuData {
  const items = useDatasets().data?.items ?? [];
  const programs = useProgramList().data?.items ?? [];
  const groups = groupFamilies(items.filter((d) => !isLeftover(d) || d.id === id), programs);
  const own = findFamily(groups, id);
  const others = listPlaces(groups.filter((g) => g !== own)).filter((o) => o.id !== id);
  const all = listPlaces(groupFamilies(items.filter((d) => !isLeftover(d)), programs)).length;
  return { tables: own?.members.map((m) => m.id) ?? [], others, all };
}

function MenuLink({ id, section }: { id: string; section: Section }) {
  return (
    <NavLink to={section.path ? `/data/${id}/${section.path}` : `/data/${id}`} end className={section.sub ? 'data-menu-link sub' : 'data-menu-link'}>
      <span>{section.label}</span>
      {section.count && <>{' '}<span className={section.count.length > 12 ? 'data-menu-count long' : 'data-menu-count'}>{section.count}</span></>}
    </NavLink>
  );
}

function TableLinks({ id, tables }: { id: string; tables: string[] }) {
  if (tables.length < 2) return null;
  return (
    <>
      <div className="data-menu-group">Tables in this family</div>
      {tables.map((t) => <Link key={t} to={`/data/${id}/details/tables?table=${encodeURIComponent(t)}`} className="data-menu-link sub">{readableName(t)}</Link>)}
    </>
  );
}

function DataMenu({ id, name, tables, sections }: { id: string; name: string; tables?: number; sections: Section[] }) {
  const { tables: members, others, all } = useMenuData(id);
  const size = Math.max(tables ?? 0, members.length);
  return (
    <nav className="data-menu" aria-label="Data sections">
      <div className="data-menu-group">{name}{size > 1 ? ` (${size} tables)` : ''}</div>
      {sections.filter((s) => !s.sub).map((s) => <MenuLink key={s.path} id={id} section={s} />)}
      <div className="data-menu-group">Details</div>
      {sections.filter((s) => s.sub).map((s) => <MenuLink key={s.path} id={id} section={s} />)}
      <TableLinks id={id} tables={members} />
      {others.length > 0 && <div className="data-menu-group">Other data</div>}
      {others.slice(0, MAX_OTHERS).map((o) => <Link key={o.id} to={`/data/${o.id}`} className="data-menu-link">{o.label}</Link>)}
      {others.length > MAX_OTHERS && <Link to="/data" className="data-menu-link">All data ({count(all)})</Link>}
    </nav>
  );
}

function currentSection(id: string, pathname: string): string {
  const prefix = `/data/${id}`;
  return pathname.startsWith(`${prefix}/`) ? pathname.slice(prefix.length + 1) : '';
}

function SectionPicker({ id, sections }: { id: string; sections: Section[] }) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  return (
    <label className="data-picker">
      <span className="visually-hidden">Section</span>
      <select value={currentSection(id, pathname)} onChange={(e) => navigate(e.target.value ? `/data/${id}/${e.target.value}` : `/data/${id}`)}>
        {sections.map((s) => <option key={s.path} value={s.path}>{s.sub ? `Details: ${s.label}` : s.label}{s.count ? ` (${s.count})` : ''}</option>)}
      </select>
    </label>
  );
}

const CONFIRM_TABS = ['', 'details/columns', 'details/tables'];

/** ConfirmFirst stands in for every tab of a dataset whose columns wait for a person's confirm. */
function ConfirmFirst({ id }: { id: string }) {
  return (
    <EmptyState heading="h1" icon="info" title="CEAP has not read this data yet"
      text="CEAP reads the data only after a person confirms what each column means. Then it builds this page on its own."
      action={<LinkButton to={`/data/${id}/details/columns`}>{CONFIRM_FIRST}</LinkButton>} />
  );
}

function DataHomeOwner({ id, tables }: { id: string; tables: string[] }) {
  const table = new URLSearchParams(useLocation().search).get('table');
  const picked = table && table !== id && tables.includes(table) ? table : undefined;
  return (
    <>
      {picked && <OwnerLine kind="dataset" id={picked} label={readableName(picked)} />}
      <OwnerLine kind="dataset" id={id} label={picked ? readableName(id) : undefined} />
      {tables.length > 1 && <FamilyOwners tables={tables} />}
    </>
  );
}

function SharedNote({ id }: { id: string }) {
  const grant = useSharedWithMe().get(id);
  if (!grant) return null;
  return <Banner tone="info" icon="info">{sharedWords(grant)}. You can read it and its numbers. Changes and setup belong to {grant.ownerUnitName ?? 'its owner'}.</Banner>;
}

function DataHomeBody({ id, waits }: { id: string; waits: boolean }) {
  const homeQuery = useDataHome(id);
  const shared = useSharedWithMe().has(id);
  const section = currentSection(id, useLocation().pathname);
  const gated = waits && homeQuery.isError && !CONFIRM_TABS.includes(section);
  const tables = homeQuery.data?.family.tables.map((t) => t.dataset) ?? [];
  return (
    <>
      <div className={shared ? 'grant-read-only' : undefined}>{gated ? <ConfirmFirst id={id} /> : <Outlet />}</div>
      {section === '' && <DataHomeOwner id={id} tables={tables} />}
    </>
  );
}

/** TestCopyNote says on every page of a test copy that it is one, so its numbers are not read as the real data's. */
export function TestCopyNote({ id }: { id: string }) {
  if (!isTestCopy(id)) return null;
  return (
    <Banner tone="info" icon="info">
      This is a test copy: CEAP loaded it to test loads and scale. Its numbers are not your real data. <Link to="/data">See your data</Link>
    </Banner>
  );
}

function DataHomeFrame({ id, family, unconfirmed }: { id: string; family?: string; unconfirmed: boolean }) {
  const home = useDataHome(id).data;
  const sections = useSections(id);
  const name = nameCase(family ?? home?.family.name ?? familyName(id));
  usePageTiming(id);
  return (
    <div className="data-home">
      <DataMenu id={id} name={name} tables={home?.family.tables.length} sections={sections} />
      <div className="data-home-main">
        <Link to="/data" className="back-link data-back"><Icon name="back" size={18} /> Data</Link>
        <SectionPicker id={id} sections={sections} />
        <SharedNote id={id} />
        <TestCopyNote id={id} />
        <DataHomeBody id={id} waits={unconfirmed} />
      </div>
    </div>
  );
}

function moveMember(id: string, main: string, search: string, sub: string): string {
  const path = sub.replace(/^\/+|\/+$/g, '');
  if (path === '' || path.startsWith('details/')) return `/data/${main}/${path || 'details/tables'}?table=${encodeURIComponent(id)}`;
  return `/data/${main}/${path}${search}`;
}

export function findMove(id: string, search: string, main?: string, sub = ''): string | undefined {
  const tab = new URLSearchParams(search).get('tab');
  if (tab !== null && tab in OLD_TABS) return OLD_TABS[tab] ? `/data/${id}/${OLD_TABS[tab]}` : `/data/${id}`;
  return main && main !== id ? moveMember(id, main, search, sub) : undefined;
}

function useFamilyOf(id: string): { id: string; name: string } | undefined {
  return useDatasets().data?.items.find((d) => d.id === id)?.family;
}

export function DataHomeLayout() {
  const { id = '' } = useParams();
  const { search, pathname } = useLocation();
  const dataset = useDataset(id);
  const family = useFamilyOf(id);
  const moved = findMove(id, search, family?.id, pathname.slice(`/data/${id}`.length));
  if (moved) return <Navigate to={moved} replace />;
  if (dataset.isPending) return <div className="page"><Skeleton /></div>;
  if (dataset.isError) return <div className="page"><ErrorState error={dataset.error} onRetry={() => void dataset.refetch()} /></div>;
  const unconfirmed = dataset.data.status === 'READY' && dataset.data.schema.status !== 'CONFIRMED';
  return <DataHomeFrame id={id} family={family?.name} unconfirmed={unconfirmed} />;
}
