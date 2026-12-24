import { countDataIssues, dataIssues } from './DataHomeLayout';
import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { useDatasets } from '../../api/queries';
import { useSoon } from '../../lib/soon';
import { familyName, nameCase } from '../../lib/words';
import { count, percent } from '../../lib/format';
import { Button, LinkButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ActionStart } from './ActionStart';
import { useDataHome, type DataHome, type QualityIssue } from './homeQueries';
import { describeFix, describeIssueShare, lacksContact, SEVERITY } from './homeWords';
import { NotReady } from './NotReady';
import { pickFindings } from './summaryWords';
import { AskBox } from './AskBox';
import { CanAnswer, StandsOut } from './CanAnswer';
import { PackCard } from './PackCard';
import { LoadTimes } from './LoadTimes';
import { StoryCard, useStory } from './StoryCard';
import { useDrawingsOn } from './drawings';
import { UnderstoodPanel } from './Understood';
import { FindingsCard, REPLACED_STATEMENTS, useModelFindings, type ModelFindings } from './FindingsCard';
import { useAsked } from './AskedQuestions';
import { useWrittenBrief, WrittenBrief } from './WrittenBrief';
import { briefTexts, shownIn } from './writtenBriefWords';
import { plainWords } from '../../lib/plainWords';

type Headline = DataHome['headline'][number];

export function formatHeadline(h: Headline): string {
  return h.unit === 'share' ? percent(h.value) : count(h.value);
}

function LeftOut({ tables }: { tables?: string[] }) {
  return tables && tables.length > 0 ? <p className="muted">Left out above 20 tables: {tables.join(', ')}.</p> : null;
}

function ContentNotes({ home }: { home: DataHome }) {
  return (
    <>
      {(home.notes ?? []).length > 0 && <ul className="plain-list notes">{(home.notes ?? []).slice(0, 2).map((n) => <li key={n}>{n}</li>)}</ul>}
      <LeftOut tables={home.leftOut} />
      {home.pages?.products !== false && <LinkButton to={`/data/${home.id}/products`} variant="outlined">See products</LinkButton>}
    </>
  );
}

/** Contents is the picture of what CEAP understood, closed to its title under the brief so the Summary keeps its word bar. */
function Contents({ home }: { home: DataHome }) {
  const plain = !useDrawingsOn();
  return <Fold title="What CEAP understood"><UnderstoodPanel id={home.id} plain={plain}><ContentNotes home={home} /></UnderstoodPanel></Fold>;
}

export function SeverityChip({ severity }: { severity?: string }) {
  const s = severity ? SEVERITY[severity] : undefined;
  return s ? <Chip tone={s.tone} title={s.hint}>{s.label}</Chip> : null;
}

/** CHORE_LEADS says who fixes a data chore: CEAP itself, or the people CEAP asks. */
const CHORE_LEADS: Record<string, string> = { ceap: 'CEAP can fix this', customers: 'Ask customers', source: 'Ask the data owner' };

/** IssueFix says who fixes an issue; blanks by design ask for no fix. */
export function IssueFix({ issue, noContact }: { issue: QualityIssue; noContact: boolean }) {
  if (issue.expected) return <span className="issue-fix muted">No fix needed</span>;
  return <span className="issue-fix">Fix: {describeFix(issue.fixBy, noContact)}</span>;
}

/** pickChore is the data chore of the top issue's own action; an issue with no action offers none. */
export function pickChore(home: DataHome, top?: QualityIssue): DataHome['actions'][number] | undefined {
  if (!top) return home.actions[0];
  return top.actionId ? home.actions.find((a) => a.id === top.actionId) : undefined;
}

/** Chore is the data chore of the top issue, drawn in the Data quality card with its button. */
function Chore({ home, top }: { home: DataHome; top?: QualityIssue }) {
  const chore = pickChore(home, top);
  if (!chore) return null;
  return (
    <div className="quality-chore">
      <span>{CHORE_LEADS[chore.by] ?? CHORE_LEADS.ceap}: {chore.title}</span>
      <ActionStart datasetId={home.id} action={chore} primary={false} />
    </div>
  );
}

function Quality({ home, hide = [] }: { home: DataHome; hide?: string[] }) {
  const issues = dataIssues(home.quality.issues).filter((i) => !hide.includes(i.id) && !i.expected).slice(0, 2);
  const total = countDataIssues(home);
  const noContact = lacksContact(home.actions);
  const title = <>Data quality {total > 0 && <Chip tone="warning">{total} {total === 1 ? 'issue' : 'issues'}</Chip>}</>;
  return (
    <Card title={title} label="Data quality">
      {total > issues.length && <p className="muted">The {issues.length} largest of {total} issues:</p>}
      <ul className="issue-list">
        {issues.map((i) => (
          <li key={i.id}>
            <div className="issue-row"><span>{plainWords(i.label)}{i.severity && <>{' '}<SeverityChip severity={i.severity} /></>}</span><IssueFix issue={i} noContact={noContact} /></div>
            <div className="meter" aria-hidden="true"><i style={{ width: `${Math.max(2, Math.round(i.share * 100))}%` }} /></div>
            <span className="muted issue-count">{describeIssueShare(i)}</span>
          </li>
        ))}
      </ul>
      <Chore home={home} top={dataIssues(home.quality.issues).find((i) => !i.expected)} />
      <LinkButton to={`/data/${home.id}/quality`} variant="outlined">See quality</LinkButton>
    </Card>
  );
}

/** firstOnly keeps the first key shown and hides the rest while the card is closed; the brief's own facts always leave. */
function firstOnly(keys: string[], repeated: string[], open: boolean): { hide: string[]; more: number } {
  const left = keys.filter((k) => !repeated.includes(k));
  const folded = open ? [] : left.slice(1);
  return { hide: [...repeated, ...folded], more: folded.length };
}

function MoreButton({ n, onOpen }: { n: number; onOpen: () => void }) {
  return n > 0 ? <Button variant="text" className="evidence-more" onClick={onOpen}>{`${n} more`}</Button> : null;
}

function keyed<T>(items: T[], key: (item: T) => string, text: (item: T) => string, said: string[]) {
  return { keys: items.map(key), repeated: items.filter((item) => shownIn(text(item), said)).map(key) };
}

function useEvidence(home: DataHome, findings: ModelFindings | undefined, said: string[]) {
  const statements = useStory(home.id).data?.statements ?? [];
  const asked = pickFindings(useAsked(home.id).data?.asked, home.standsOut);
  const items = findings?.items ?? [];
  const story = keyed(statements, (s) => s.id, (s) => s.text, said);
  return {
    found: items.length > 0,
    story: { keys: story.keys, repeated: [...(items.length > 0 ? REPLACED_STATEMENTS : []), ...story.repeated] },
    models: keyed(items, (f) => f.finder, (f) => f.text, said),
    standsOut: keyed(asked, (f) => f.key, (f) => f.text, said),
  };
}

/** Evidence is the story, what the models found and what stands out under one heading, each closed to its first item. */
function Evidence({ home, findings, said }: { home: DataHome; findings?: ModelFindings; said: string[] }) {
  const [open, setOpen] = useState({ story: false, models: false, standsOut: false });
  const e = useEvidence(home, findings, said);
  const story = firstOnly(e.story.keys, e.story.repeated, open.story);
  const models = firstOnly(e.models.keys, e.models.repeated, open.models);
  const standsOut = firstOnly(e.standsOut.keys, e.standsOut.repeated, open.standsOut);
  return (
    <section className="evidence" aria-label="The evidence">
      <h2 className="evidence-heading">The evidence</h2>
      <div id="story"><StoryCard id={home.id} hide={story.hide} /><MoreButton n={story.more} onOpen={() => setOpen({ ...open, story: true })} /></div>
      <div className="summary-cards summary-found">
        {e.found && <div><FindingsCard id={home.id} findings={findings} hide={models.hide} /><MoreButton n={models.more} onOpen={() => setOpen({ ...open, models: true })} /></div>}
        <div><StandsOut home={home} hide={standsOut.hide} /><MoreButton n={standsOut.more} onOpen={() => setOpen({ ...open, standsOut: true })} /></div>
      </div>
    </section>
  );
}

/** Later holds the cards under the brief, which read only once the brief has come back, so the brief gets the connections first. */
function Later({ id, home, said }: { id: string; home: DataHome; said: string[] }) {
  const findings = useModelFindings(id).data;
  return (
    <>
      <Evidence home={home} findings={findings} said={said} />
      <Contents home={home} />
      <CanAnswer home={home} />
      <PackCard id={id} />
    </>
  );
}

interface Named {
  id: string;
  name: string;
}

function Rest({ id, home, ready, said }: { id: string; home?: DataHome; ready: boolean; said: string[] }) {
  if (!home) return <Skeleton label="Loading the summary" />;
  return <><Quality home={home} />{ready && <Later id={id} home={home} said={said} />}</>;
}

/** Page draws the brief as soon as its family is known; the cards that need the home wait for it, the cards under the
 * brief also for the brief. */
function Page({ id, family, home }: { id: string; family: Named; home?: DataHome }) {
  const query = useWrittenBrief(family.id);
  const brief = query.data ?? undefined;
  const late = useSoon(LATER_MS);
  const current = home?.family.tables.find((t) => t.dataset === brief?.main.table)?.version;
  return (
    <div className="data-page summary">
      <PageHeader title={family.name} />
      <WrittenBrief datasetId={id} familyId={family.id} name={family.name} current={current} costFold={home && <LoadTimes timing={home.timing} />} />
      <section className="summary-ask" aria-label="Ask CEAP"><AskBox id={id} compact /></section>
      <Rest id={id} home={home} ready={!query.isPending || late} said={briefTexts(brief)} />
    </div>
  );
}

/** LATER_MS is the longest the cards under the brief wait for it. */
const LATER_MS = 4000;

type ListItem = { id: string; status?: string; confirmed?: boolean; family?: { id: string; name?: string } | null };

/** familyOf names a dataset's family from the data list, so the brief can be read before the home answers; '' while the list loads. */
export function familyOf(items: ListItem[] | undefined, id: string): string {
  const d = items?.find((i) => i.id === id);
  return d ? d.family?.id ?? d.id : '';
}

function listFamily(items: ListItem[] | undefined, id: string): Named | undefined {
  const d = items?.find((i) => i.id === id);
  if (!d || d.status !== 'READY' || d.confirmed === false) return undefined;
  return { id: familyOf(items, id), name: nameCase(d.family?.name ?? familyName(familyOf(items, id))) };
}

export function Summary() {
  const { id = '' } = useParams();
  const listed = listFamily(useDatasets().data?.items, id);
  const home = useDataHome(id);
  if (home.isError) return <NotReady what="The summary" error={home.error} onRetry={() => void home.refetch()} action={<LinkButton to={`/data/${id}/details/tables`} variant="outlined">See the tables</LinkButton>} />;
  const family = home.data ? { id: home.data.family.id, name: nameCase(home.data.family.name) } : listed;
  if (!family) return <Skeleton label="Loading the summary" />;
  return <Page id={id} family={family} home={home.data} />;
}
