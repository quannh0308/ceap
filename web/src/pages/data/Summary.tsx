import { useParams } from 'react-router-dom';
import { count, percent } from '../../lib/format';
import { LinkButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ActionStart } from './ActionStart';
import { useBrain, useDataHome, type DataHome } from './homeQueries';
import { describeFix, lacksContact, SEVERITY, WHO } from './homeWords';
import { NotReady } from './NotReady';
import { describeExpected, describeLearned, findModel } from './brainWords';
import { useProposals } from './briefQueries';
import { SOURCES } from './proposalWords';

type Headline = DataHome['headline'][number];

export function formatHeadline(h: Headline): string {
  return h.unit === 'share' ? percent(h.value) : count(h.value);
}

function Headlines({ items }: { items: Headline[] }) {
  return (
    <ul className="headlines" aria-label="Headline numbers">
      {items.slice(0, 4).map((h) => (
        <li key={h.label} className="headline">
          <span className="headline-value">{formatHeadline(h)}</span>
          <span className="headline-label">{h.label}{h.note ? `, ${h.note}` : ''}</span>
        </li>
      ))}
    </ul>
  );
}

function Contents({ home }: { home: DataHome }) {
  return (
    <Card title="What it contains">
      <ul className="value-list">
        {home.contains.map((c) => <li key={c.dataset}><span>{c.label}</span><span className="muted">{count(c.rows)}</span></li>)}
      </ul>
      {(home.notes ?? []).length > 0 && <ul className="plain-list notes">{(home.notes ?? []).slice(0, 2).map((n) => <li key={n}>{n}</li>)}</ul>}
      <LinkButton to={`/data/${home.id}/products`} variant="outlined">See products</LinkButton>
    </Card>
  );
}

export function SeverityChip({ severity }: { severity?: string }) {
  const s = severity ? SEVERITY[severity] : undefined;
  return s ? <Chip tone={s.tone} title={s.hint}>{s.label}</Chip> : null;
}

function Quality({ home }: { home: DataHome }) {
  const issues = home.quality.issues.slice(0, 5);
  const noContact = lacksContact(home.actions);
  const title = <>Data quality {issues.length > 0 && <Chip tone="warning">{issues.length} {issues.length === 1 ? 'issue' : 'issues'}</Chip>}</>;
  return (
    <Card title={title} label="Data quality">
      <p className="muted">{percent(home.quality.completeness)} of records complete.</p>
      <ul className="issue-list">
        {issues.map((i) => (
          <li key={i.id}>
            <div className="issue-row"><span>{i.label}{i.severity && <>{' '}<SeverityChip severity={i.severity} /></>}</span><span className="issue-fix">Fix: {describeFix(i.fixBy, noContact)}</span></div>
            <div className="meter" aria-hidden="true"><i style={{ width: `${Math.max(2, Math.round(i.share * 100))}%` }} /></div>
            <span className="muted issue-count">{count(i.count)} {i.unit}</span>
          </li>
        ))}
      </ul>
      <LinkButton to={`/data/${home.id}/quality`} variant="outlined">See quality</LinkButton>
    </Card>
  );
}

function Suggested({ home }: { home: DataHome }) {
  return (
    <Card title="Suggested actions" variant="elevated">
      <ol className="suggested-list">
        {home.actions.slice(0, 3).map((a, i) => (
          <li key={a.id} className="suggested">
            <span className="who">{WHO[a.by] ?? a.by}</span>
            <strong>{a.title}</strong>
            <span className="muted">{a.why}{a.expectedValue !== undefined && <>{' '}<span className="expected">{describeExpected(a)}.</span></>}</span>
            <ActionStart datasetId={home.id} action={a} primary={i === 0} />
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

function TopProposal({ id }: { id: string }) {
  const top = useProposals(id).data?.proposals[0];
  if (!top) return null;
  const source = SOURCES[top.source] ?? SOURCES.data;
  return (
    <Card title={<>Top proposal: {top.title} <Chip tone={source.tone}>{source.label}</Chip></>} label="Top proposal" variant="elevated">
      {top.summary && <p className="verdict">{top.summary}</p>}
      {top.risks[0] && <p className="muted">Risk: {top.risks[0]}</p>}
      <LinkButton to={`/data/${id}/proposals`} variant="outlined">See all proposals</LinkButton>
    </Card>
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
      <TopProposal id={id} />
      <Headlines items={home.data.headline} />
      <Learned home={home.data} />
      <div className="summary-cards">
        <Contents home={home.data} />
        <Quality home={home.data} />
        <Suggested home={home.data} />
      </div>
    </div>
  );
}
