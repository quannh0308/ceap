import { PinnedValue } from '../work/SourcePanel';
import { Link, useParams } from 'react-router-dom';
import { count, percent } from '../../lib/format';
import { LinkButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ActionStart } from './ActionStart';
import { useBrain, useDataHome, type DataHome } from './homeQueries';
import { describeFix, describeIssueShare, lacksContact, SEVERITY, WHO } from './homeWords';
import { NotReady } from './NotReady';
import { describeExpected, describeLearned, findModel } from './brainWords';
import { useProposals, type GoalProposal } from './briefQueries';
import type { components } from '../../api/schema';
import { describeEffect, describeMeasure } from './summaryWords';
import { PROPOSAL_STATES } from './proposalWords';
import { CanAnswer, StandsOut } from './CanAnswer';
import { PackCard } from './PackCard';
import { LoadTimes } from './LoadTimes';
import { StoryCard } from './StoryCard';
import { useDrawingsOn } from './drawings';
import { UnderstoodPanel } from './Understood';

type Headline = DataHome['headline'][number];
type BusinessAction = components['schemas']['BusinessAction'];

export function formatHeadline(h: Headline): string {
  return h.unit === 'share' ? percent(h.value) : count(h.value);
}

function Headlines({ items }: { items: Headline[] }) {
  return (
    <ul className="headlines" aria-label="Headline numbers">
      {items.slice(0, 4).map((h) => (
        <li key={h.label} className="headline">
          <span className="headline-value">{h.pin ? <PinnedValue value={h.value} unit={h.unit ?? 'count'} pin={h.pin} label={h.label} /> : formatHeadline(h)}</span>
          <span className="headline-label">{h.label}{h.note ? `, ${h.note}` : ''}</span>
        </li>
      ))}
    </ul>
  );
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

function Contents({ home }: { home: DataHome }) {
  return <UnderstoodPanel id={home.id} plain={!useDrawingsOn()}><ContentNotes home={home} /></UnderstoodPanel>;
}

export function SeverityChip({ severity }: { severity?: string }) {
  const s = severity ? SEVERITY[severity] : undefined;
  return s ? <Chip tone={s.tone} title={s.hint}>{s.label}</Chip> : null;
}

function Quality({ home }: { home: DataHome }) {
  const issues = home.quality.issues.slice(0, 3);
  const total = home.quality.total ?? home.quality.issues.length;
  const noContact = lacksContact(home.actions);
  const title = <>Data quality {total > 0 && <Chip tone="warning">{total} {total === 1 ? 'issue' : 'issues'}</Chip>}</>;
  return (
    <Card title={title} label="Data quality">
      <p className="muted">{percent(home.quality.completeness)} of values filled.{total > issues.length ? ` The ${issues.length} largest of ${total} issues:` : ''}</p>
      <ul className="issue-list">
        {issues.map((i) => (
          <li key={i.id}>
            <div className="issue-row"><span>{i.label}{i.severity && <>{' '}<SeverityChip severity={i.severity} /></>}</span><span className="issue-fix">Fix: {describeFix(i.fixBy, noContact)}</span></div>
            <div className="meter" aria-hidden="true"><i style={{ width: `${Math.max(2, Math.round(i.share * 100))}%` }} /></div>
            <span className="muted issue-count">{describeIssueShare(i)}</span>
          </li>
        ))}
      </ul>
      <LinkButton to={`/data/${home.id}/quality`} variant="outlined">See quality</LinkButton>
    </Card>
  );
}

function TopBusiness({ id, action }: { id: string; action: BusinessAction }) {
  return (
    <li className="suggested business-lead">
      <span className="who">Top action · {action.who}</span>
      <strong>{action.title}</strong>
      <dl className="business-facts compact">
        <dt>Expected effect</dt><dd>{describeEffect(action)}</dd>
        <dt>Measured by</dt><dd>{describeMeasure(action)}</dd>
      </dl>
      <LinkButton to={`/data/${id}/actions`} variant="filled">See the plan</LinkButton>
    </li>
  );
}

function Suggested({ home }: { home: DataHome }) {
  const business = useProposals(home.id).data?.business ?? [];
  const top = business[0];
  const chores = home.actions.slice(0, top ? 1 : 2);
  return (
    <Card title="Suggested actions" variant="elevated" label="Suggested actions">
      <ol className="suggested-list">
        {top && <TopBusiness id={home.id} action={top} />}
        {chores.map((a, i) => (
          <li key={a.id} className={top ? 'suggested chore' : 'suggested'}>
            <span className="who">{top ? 'Data chore · ' : ''}{WHO[a.by] ?? a.by}</span>
            <strong>{a.title}</strong>
            <span className="muted" title={a.why}>{!top && a.why}{a.expectedValue !== undefined && <>{top ? '' : ' '}<span className="expected">{describeExpected(a)}.</span></>}</span>
            <ActionStart datasetId={home.id} action={a} primary={!top && i === 0} />
          </li>
        ))}
      </ol>
      <LinkButton to={`/data/${home.id}/actions`} variant="text">All actions</LinkButton>
    </Card>
  );
}

function Learned({ home }: { home: DataHome }) {
  const models = useBrain(home.id).data?.models ?? [];
  const valued = home.actions.filter((a) => a.expectedValue !== undefined);
  const lines = models.flatMap((m) => {
    const action = valued.find((a) => findModel(a, [m]));
    const line = action ? describeLearned(m, action.kind === 'check' ? action : undefined) : undefined;
    return line ? [{ name: m.name, line }] : [];
  });
  if (lines.length === 0) return null;
  return (
    <Card title="What CEAP learned" label="What CEAP learned">
      <ul className="plain-list">{lines.map((l) => <li key={l.name}>{l.line}</li>)}</ul>
      <LinkButton to={`/data/${home.id}/brain`} variant="text">How CEAP learned this</LinkButton>
    </Card>
  );
}

export function describeTop(top: GoalProposal): string {
  const action = top.actions[0];
  const expected = top.expected.value === undefined ? undefined : `about ${count(top.expected.value)} expected`;
  return [action && `${count(action.count)} ${action.unit}`, expected].filter(Boolean).join(', ');
}

function TopProposal({ id }: { id: string }) {
  const top = useProposals(id).data?.proposals[0];
  if (!top) return null;
  const state = PROPOSAL_STATES[top.state] ?? PROPOSAL_STATES.open;
  const does = describeTop(top);
  return (
    <section className="top-proposal" aria-label="Top proposal">
      <span className="who">Top proposal</span>{' '}
      <strong>{top.title}</strong>{' '}
      <Chip tone={state.tone}>{state.label}</Chip>
      {does && <span className="muted top-proposal-does">{does}.</span>}{' '}
      <Link to={`/data/${id}/proposals`}>All proposals</Link>
    </section>
  );
}

export function Summary() {
  const { id = '' } = useParams();
  const home = useDataHome(id);
  if (home.isPending) return <Skeleton label="Loading the summary" />;
  if (home.isError) return <NotReady what="The summary" action={<LinkButton to={`/data/${id}/details/tables`} variant="outlined">See the tables</LinkButton>} />;
  return (
    <div className="data-page summary">
      <PageHeader title={home.data.family.name} subtitle={home.data.sentence} />
      <Headlines items={home.data.headline} />
      <div className="summary-cards">
        <Suggested home={home.data} />
        <Quality home={home.data} />
      </div>
      <div id="story"><StoryCard id={id} /></div>
      <StandsOut home={home.data} />
      <LoadTimes timing={home.data.timing} />
      <TopProposal id={id} />
      <Contents home={home.data} />
      <CanAnswer home={home.data} />
      <PackCard id={id} />
      <Learned home={home.data} />
    </div>
  );
}
