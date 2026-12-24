import { useQueries } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card, PageHeader, Skeleton } from '../../ui/Surfaces';
import { isLoadFailure } from './NotReady';
import { countDataIssues, dataIssues, isOwnProblem } from './DataHomeLayout';
import { useState } from 'react';
import { readView, ViewToggle } from '../work/Flows';
import { DatasetChecks } from '../DatasetChecks';
import { FitChips, FixButton, type Finding } from '../DatasetStory';
import { ActionStart } from './ActionStart';
import { useActions, useDataHome, type DataHome, type QualityIssue, type SuggestedAction } from './homeQueries';
import { describeIssueShare, lacksContact } from './homeWords';
import { IssueFix, SeverityChip } from './Summary';
import { meansNone, Readings } from './Readings';
import { CleanRules, FieldStarts, Outliers } from './CleanRules';
import { plainWords } from '../../lib/plainWords';
import { familyName } from '../../lib/words';

function IssueRow({ id, issue, action, noContact }: { id: string; issue: QualityIssue; action?: SuggestedAction; noContact: boolean }) {
  return (
    <li className="quality-issue">
      <div className="issue-row"><strong>{plainWords(issue.label)}{issue.severity && <>{' '}<SeverityChip severity={issue.severity} /></>}</strong><span className="muted">{describeIssueShare(issue)}</span></div>
      <div className="meter" aria-hidden="true"><i style={{ width: `${Math.max(2, Math.round(issue.share * 100))}%` }} /></div>
      <div className="issue-row">
        <IssueFix issue={issue} noContact={noContact} />
        {action && <ActionStart datasetId={id} action={action} />}
      </div>
    </li>
  );
}

type TableNumbers = NonNullable<DataHome['numbers']>['tables'][number];

/** TableCompleteness lists each table's own share of values filled beside the family value. */
function TableCompleteness({ tables }: { tables: TableNumbers[] }) {
  const shown = tables.filter((t) => (t.cells ?? 0) > 0);
  if (shown.length < 2) return null;
  return (
    <ul className="value-list" aria-label="Values filled per table">
      {shown.map((t) => <li key={t.dataset}><span>{familyName(t.dataset)}</span><span className="muted">{percent((t.filled ?? 0) / (t.cells ?? 1))} of values filled</span></li>)}
    </ul>
  );
}

function describeOpen(total: number | undefined, shown: number): string {
  return total && total > shown ? `${total} issues open; the ${shown} that matter most are below. ` : '';
}

function IssuesMissing({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  if (!isLoadFailure(error)) return <Card title="Issues"><p className="muted">The issue list is not ready yet. The checks below still work.</p></Card>;
  return <Card title="Issues"><p className="muted">The issue list could not load just now. The checks below still work.</p><Button variant="outlined" onClick={onRetry}>Try again</Button></Card>;
}

function Issues({ id }: { id: string }) {
  const home = useDataHome(id);
  const actions = useActions(id).data?.actions ?? [];
  if (home.isPending) return <Skeleton label="Loading issues" />;
  if (home.isError) return <IssuesMissing error={home.error} onRetry={() => void home.refetch()} />;
  const { completeness } = home.data.quality;
  const issues = dataIssues(home.data.quality.issues);
  return (
    <Card title={`Data issues (${countDataIssues(home.data)})`} variant="elevated">
      <p className="muted">{percent(completeness)} of values filled. {describeOpen(home.data.quality.total, issues.length)}Ranked by how much each gap matters, then by size.</p>
      <TableCompleteness tables={home.data.numbers?.tables ?? []} />
      {issues.length === 0 ? <p>No issues found.</p> : (
        <ul className="issue-list">
          {issues.map((i) => <IssueRow key={i.id} id={id} issue={i} action={actions.find((a) => a.id === i.actionId)} noContact={lacksContact(actions)} />)}
        </ul>
      )}
    </Card>
  );
}

export function listOtherFixes(issues: QualityIssue[], findings: Finding[][], tables: string[], none: string[] = []): { dataset: string; finding: Finding }[] {
  const covered = new Set([...issues.filter((i) => i.actionId).map((i) => `${i.dataset}:${i.column ?? ''}`), ...none]);
  return findings.flatMap((list, n) => list
    .filter((f) => f.failing > 0 && (f.fit?.template || f.fit?.goal) && !covered.has(`${tables[n]}:${f.column}`))
    .map((f) => ({ dataset: tables[n], finding: f })));
}

function useFamilyFindings(tables: string[]): Finding[][] {
  const api = useApi();
  const results = useQueries({
    queries: tables.map((t) => ({ queryKey: ['insights', t], queryFn: async () => readData(await api.GET('/datasets/{id}/insights', { params: { path: { id: t } } })) })),
  });
  return results.map((r) => r.data?.findings ?? []);
}

function OtherFixes({ issues, tables, none }: { issues: QualityIssue[]; tables: string[]; none: string[] }) {
  const fixes = listOtherFixes(issues, useFamilyFindings(tables), tables, none);
  if (fixes.length === 0) return null;
  return (
    <Card title="More fixes CEAP can run">
      <p className="muted">Issues in single tables that the list above does not cover yet, each with the cheapest fix.</p>
      <ul className="plain-list health-list" aria-label="More fixes">
        {fixes.map(({ dataset, finding }) => (
          <li key={`${dataset}:${finding.checkId}`} className="health-row">
            <p className="health-sentence">{plainWords(finding.sentence ?? finding.explain)}</p>
            <p className="muted">{percent(finding.share)} of {familyName(dataset)}</p>
            <FitChips finding={finding} />
            {finding.fit && <p className="muted">{plainWords(finding.fit.reason)}</p>}
            <FixButton datasetId={dataset} finding={finding} />
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** OwnProblems are the problems CEAP found in itself, listed apart from the data issues and only in Engineer view. */
function OwnProblems({ id }: { id: string }) {
  const [view, setView] = useState(readView);
  const own = (useDataHome(id).data?.quality.issues ?? []).filter(isOwnProblem);
  if (own.length === 0) return null;
  return (
    <Card title={`CEAP's own problems (${own.length})`}>
      <ViewToggle view={view} onChange={setView} />
      {view === 'engineer'
        ? <ul className="plain-list" aria-label="CEAP's own problems">{own.map((i) => <li key={i.id}>{plainWords(i.label)}</li>)}</ul>
        : <p className="muted">Problems in CEAP's own recipes, ideas and pages, not in your data. CEAP fixes them; Engineer view lists them.</p>}
    </Card>
  );
}

function FamilyFixes({ id }: { id: string }) {
  const home = useDataHome(id);
  if (!home.data) return null;
  const none = (home.data.readings ?? []).filter(meansNone).map((r) => `${r.dataset}:${r.column}`);
  return (
    <>
      <Readings home={home.data} />
      <OtherFixes issues={home.data.quality.issues} tables={home.data.family.tables.map((t) => t.dataset)} none={none} />
    </>
  );
}

export function Quality() {
  const { id = '' } = useParams();
  return (
    <div className="data-page">
      <PageHeader title="Quality" subtitle="What is missing or wrong, and who can fix it. The side menu counts the data issues; the cleaning rules and unusual values below are listed by kind. Problems in CEAP itself are listed apart, last." />
      <Issues id={id} />
      <CleanRules id={id} />
      <Outliers id={id} />
      <FieldStarts id={id} />
      <FamilyFixes id={id} />
      <DatasetChecks id={id} />
      <OwnProblems id={id} />
    </div>
  );
}
