import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, useSyncExternalStore, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { Button, LinkButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Icon } from '../../ui/Icon';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem, Skeleton } from '../../ui/Surfaces';
import {
  builtLines, costLine, costParts, DATA_STATES, describePhone, describeRun, describeStale, describeVersion, DOMAINS, dropControls, localClock,
  localTime, plainMeasured, SETTERS, splitTitle, testWork,
  type BriefDomain, type BriefItem, type BriefSuggestion, type PracticeState, type WrittenBrief as Brief,
} from './writtenBriefWords';
import { useRecipes } from './recipeQueries';
import { readView, ViewToggle } from '../work/Flows';
import './writtenBrief.css';

const PHONE = '(max-width: 599px)';

function subscribePhone(onChange: () => void): () => void {
  if (typeof window.matchMedia !== 'function') return () => undefined;
  const query = window.matchMedia(PHONE);
  query.addEventListener?.('change', onChange);
  return () => query.removeEventListener?.('change', onChange);
}

function readPhone(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(PHONE).matches;
}

/** usePhone follows the 599 px breakpoint, so the phone layout can show fewer words, not only hide them with CSS. */
export function usePhone(): boolean {
  return useSyncExternalStore(subscribePhone, readPhone, () => false);
}

/** useWrittenBrief reads CEAP's brief of a family; a family with no brief yet, or a stage without the composer, reads as none. */
export function useWrittenBrief(familyId: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['written-brief', familyId],
    queryFn: async (): Promise<Brief | null> => {
      const res = await api.GET('/families/{id}/written-brief', { params: { path: { id: familyId } } });
      return res.data ?? null;
    },
    enabled: familyId !== '',
    retry: false,
  });
}

function useSetDomain(familyId: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (domain: string) => readData(await api.PUT('/families/{id}/domain', { params: { path: { id: familyId } }, body: { domain } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['written-brief', familyId] }),
  });
}

function DomainPicker({ familyId, domain, onClose }: { familyId: string; domain: BriefDomain; onClose: () => void }) {
  const [pick, setPick] = useState(domain.id || DOMAINS[0].id);
  const save = useSetDomain(familyId);
  const notify = useSnackbar();
  const submit = () => save.mutate(pick, {
    onSuccess: () => { notify('Kind saved. CEAP writes the brief again.'); onClose(); },
    onError: (err) => notify(`Could not save the kind: ${describeProblem(err)}`),
  });
  return (
    <span className="brief-domain-picker">
      <label>
        <span className="visually-hidden">Kind of data</span>
        <select value={pick} onChange={(e) => setPick(e.target.value)}>
          {DOMAINS.map((d) => <option key={d.id} value={d.id}>{d.label}</option>)}
        </select>
      </label>
      <Button variant="tonal" onClick={submit} disabled={save.isPending}>Save</Button>
      <Button variant="text" onClick={onClose}>Cancel</Button>
    </span>
  );
}

function DomainControl({ familyId, domain }: { familyId: string; domain: BriefDomain }) {
  const [open, setOpen] = useState(false);
  if (!domain.changeable) return null;
  if (open) return <DomainPicker familyId={familyId} domain={domain} onClose={() => setOpen(false)} />;
  return <button type="button" className="brief-control" onClick={() => setOpen(true)}>{domain.state === 'not_recognised' ? 'Pick a kind' : 'Change'}</button>;
}

/** More is a fold whose closed state shows the one word "More". */
function More({ children }: { children: ReactNode }) {
  return (
    <details className="brief-more">
      <summary>More</summary>
      <div className="brief-more-body">{children}</div>
    </details>
  );
}

/** ReadAs is the fold of an item that says how CEAP read it; its closed state is an icon, so it adds no visible word. */
function ReadAs({ text }: { text?: string }) {
  if (!text) return null;
  return (
    <details className="brief-read-as">
      <summary aria-label="How CEAP read this" title="How CEAP read this"><Icon name="info" size={16} /></summary>
      <p className="muted">CEAP read this as: {text}</p>
    </details>
  );
}

function AnalysedFold({ analysed: a }: { analysed: Brief['analysed'] }) {
  const tables = a.tables ?? [];
  if (tables.length === 0 && !a.honesty && !a.fold) return null;
  return (
    <More>
      {a.fold && <p>{a.fold}</p>}
      {tables.length > 0 && <ul className="plain-list">{tables.map((t) => <li key={t.noun}>{t.noun}: {t.rows.toLocaleString('en-US')}</li>)}</ul>}
      {a.honesty && <p className="muted">{a.honesty}</p>}
    </More>
  );
}

function Analysed({ familyId, brief }: { familyId: string; brief: Brief }) {
  return (
    <div className="brief-section" aria-label="Analysed">
      <span>{dropControls(brief.analysed.text)}</span>{' '}
      <span className="brief-controls"><DomainControl familyId={familyId} domain={brief.analysed.domain} /><AnalysedFold analysed={brief.analysed} /></span>
    </div>
  );
}

function SourceLink({ source }: { source?: BriefItem['source'] }) {
  if (!source) return null;
  const title = [source.title, source.quote && `"${source.quote}"`, `read ${source.read}`].filter(Boolean).join(', ');
  return <a href={source.url} target="_blank" rel="noreferrer" title={title}>Source</a>;
}

/** describePractice is both parts of a practice's state chip in short words, as "In force · Not your call". */
export function describePractice(state: PracticeState): string {
  return `${DATA_STATES[state.data].chip} · ${SETTERS[state.setter].chip}`;
}

/** practiceTitle is the chip's tooltip: both parts in full, and who sets the lever when the playbook names them. */
export function practiceTitle(state: PracticeState): string {
  const full = `${DATA_STATES[state.data].label} · ${SETTERS[state.setter].label}`;
  return state.setterName ? `${full}: set by ${state.setterName}` : full;
}

function PracticeChip({ state }: { state?: PracticeState }) {
  if (!state) return null;
  return <Chip tone={DATA_STATES[state.data].tone} title={practiceTitle(state)}>{describePractice(state)}</Chip>;
}

/** Numbered draws a numbered list; on a phone it shows the first item and folds the rest under "N more". */
function Numbered<T>({ items, phone, draw }: { items: T[]; phone: boolean; draw: (item: T) => ReactNode }) {
  const first = phone ? items.slice(0, 1) : items;
  const rest = phone ? items.slice(1) : [];
  return (
    <>
      <ol className="brief-list">{first.map(draw)}</ol>
      {rest.length > 0 && (
        <details className="brief-rest">
          <summary>{rest.length} more</summary>
          <ol className="brief-list" start={2}>{rest.map(draw)}</ol>
        </details>
      )}
    </>
  );
}

const LEARNT_NONE_STORED = ['CEAP learnt nothing it can say yet: no fact passed its checks.', 'No finding to show yet: none of the facts CEAP tried on this data passed its checks.'];
export const LEARNT_NONE = "No finding to show here yet: CEAP's checks held back every sentence it wrote about this data. Counts shown elsewhere on this page are read straight from the data.";

const RECIPE_LINK = /^\/data\/([^/]+)\/recipes\/([^/?#]+)/;

/** RecipeLink links a learnt line to the recipe it was measured on, unless that recipe is a test a build made. */
function RecipeLink({ link }: { link: string }) {
  const [, family = '', rid = ''] = RECIPE_LINK.exec(link) ?? [];
  const recipe = useRecipes(family, family !== '').data?.recipes.find((r) => r.recipeId === rid);
  if (!recipe || recipe.test) return null;
  return <> <Link to={link}>See the recipe</Link></>;
}

function LearntItem({ item }: { item: BriefItem }) {
  return (
    <li key={item.text}>
      <span>{dropControls(plainMeasured(item.text))}</span>
      {item.link && RECIPE_LINK.test(item.link) && <RecipeLink link={item.link} />}
      {item.practice && <> <PracticeChip state={item.practice} /></>}
      {item.source && <> <SourceLink source={item.source} /></>}
      <ReadAs text={item.readAs} />
    </li>
  );
}

function Learnt({ items, phone }: { items: BriefItem[]; phone: boolean }) {
  return (
    <div className="brief-section" aria-label="Learnt">
      <h3 className="brief-heading">CEAP learnt</h3>
      {items.length === 0 || items.every((i) => LEARNT_NONE_STORED.includes(i.text))
        ? <p>{LEARNT_NONE}</p>
        : <Numbered items={items.slice(0, 3)} phone={phone} draw={(i) => <LearntItem key={i.text} item={i} />} />}
    </div>
  );
}

function SuggestItem({ datasetId, item }: { datasetId: string; item: BriefSuggestion }) {
  return (
    <li key={item.actionId}>
      <span>{dropControls(item.text)}</span>
      {item.state && <> <PracticeChip state={item.state} /></>}
      {item.source && <> <SourceLink source={item.source} /></>}
      {' '}{item.kind === 'chore'
        ? <LinkButton to={`/data/${datasetId}/quality`} variant="text">See the data</LinkButton>
        : <LinkButton to={`/data/${datasetId}/actions?why=${encodeURIComponent(item.actionId)}`} variant="text">See the plan</LinkButton>}
    </li>
  );
}

function Suggests({ datasetId, items, note, phone }: { datasetId: string; items: BriefSuggestion[]; note?: string; phone: boolean }) {
  return (
    <div className="brief-section" aria-label="Suggests">
      <h3 className="brief-heading">CEAP suggests</h3>
      {items.length > 0 && <Numbered items={items.slice(0, 3)} phone={phone} draw={(s) => <SuggestItem key={s.actionId} datasetId={datasetId} item={s} />} />}
      {(note || items.length === 0) && <p className="brief-note">{note || 'CEAP suggests nothing yet: no action passed its checks.'}</p>}
    </div>
  );
}

/** Line is one of Built, Runs on its own and Costs: a bold run-in title, one sentence (one key value on a phone) and a More fold. */
function Line({ section, title, text, phone, children }: { section: 'built' | 'runs' | 'cost'; title: string; text: string; phone: boolean; children: ReactNode }) {
  const shown = phone ? describePhone(section, text) : dropControls(text);
  const { rest } = splitTitle(shown, title);
  return (
    <div className="brief-section brief-line" aria-label={title}>
      <span><strong>{title}</strong>{rest}</span> <More>{children}</More>
    </div>
  );
}

function BuiltFold({ built }: { built: Brief['built'] }) {
  const lines = builtLines(built.items);
  return (
    <>
      {lines.length > 0 ? <ul className="plain-list">{lines.map((l, i) => <li key={`${i}-${l}`}>{l}</li>)}</ul> : built.fold && <p>{built.fold}</p>}
      {built.readAt && <p className="muted">Read at {localTime(built.readAt)}.</p>}
    </>
  );
}

function RunsFold({ runs }: { runs: Brief['runs'] }) {
  const items = runs.items.filter((r) => !testWork(r.title ?? ''));
  return (
    <>
      {items.length > 0
        ? <ul className="plain-list">{items.map((r, i) => <li key={`${i}-${r.trigger}`}>{describeRun(r)}</li>)}</ul>
        : runs.fold && <p>{localClock(runs.fold)}</p>}
      {runs.readAt && <p className="muted">Read at {localTime(runs.readAt)}.</p>}
    </>
  );
}

function CostFold({ cost, extra }: { cost: Brief['cost']; extra?: ReactNode }) {
  const services = Object.entries(cost.byService ?? {});
  return (
    <>
      {cost.fold && <p>{dropControls(cost.fold)}</p>}
      {services.length > 0 && <ul className="plain-list">{services.map(([s, usd]) => <li key={s}>{costLine(s, usd)}</li>)}</ul>}
      <p className="muted">Estimates, from {cost.source === 'ledger' ? "CEAP's cost records" : 'the data job runs'}. Not counted: {costParts(cost.notCounted)}.</p>
      {extra}
    </>
  );
}

/** Sections draws the brief; what CEAP built and what it costs are about CEAP itself, so only Engineer view shows them. */
function Sections({ datasetId, familyId, brief, costFold, engineer }: { datasetId: string; familyId: string; brief: Brief; costFold?: ReactNode; engineer: boolean }) {
  const phone = usePhone();
  return (
    <>
      <Analysed familyId={familyId} brief={brief} />
      <Learnt items={brief.learnt} phone={phone} />
      {engineer && <Line section="built" title="Built" text={brief.built.text} phone={phone}><BuiltFold built={brief.built} /></Line>}
      <Line section="runs" title="Runs on its own" text={localClock(brief.runs.text)} phone={phone}><RunsFold runs={brief.runs} /></Line>
      {engineer && <Line section="cost" title="Costs" text={brief.cost.text} phone={phone}><CostFold cost={brief.cost} extra={costFold} /></Line>}
      <Suggests datasetId={datasetId} items={brief.suggests} note={brief.suggestsNote} phone={phone} />
    </>
  );
}

interface WrittenBriefProps {
  datasetId: string;
  familyId: string;
  name: string;
  current?: number;
  costFold?: ReactNode;
}

/** WrittenBrief is CEAP's brief at the top of the Summary: Analysed, Learnt, Built, Runs on its own, Costs and Suggests, then the version line. */
export function WrittenBrief({ datasetId, familyId, name, current, costFold }: WrittenBriefProps) {
  const query = useWrittenBrief(familyId);
  const [view, setView] = useState(readView);
  if (query.isPending) return <Skeleton label="Loading CEAP's brief" />;
  const brief = query.data;
  if (!brief) {
    return (
      <Card title="CEAP's brief" label="CEAP's brief" variant="elevated">
        <p>CEAP is still reading this data. It writes the brief when the understanding run of the newest version ends.</p>
      </Card>
    );
  }
  const engineer = view === 'engineer';
  const stale = describeStale(brief, current, engineer);
  return (
    <Card title="CEAP's brief" label="CEAP's brief" variant="elevated">
      <div className="written-brief">
        <ViewToggle view={view} onChange={setView} />
        {stale && <p className="muted brief-stale">{stale}</p>}
        <Sections datasetId={datasetId} familyId={familyId} brief={brief} costFold={costFold} engineer={engineer} />
        <p className="muted brief-version">{describeVersion(brief, name, engineer)}</p>
      </div>
    </Card>
  );
}
