import { useQueries } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { readableName } from '../../lib/words';
import { count, percent } from '../../lib/format';
import { Card, PageHeader, Skeleton } from '../../ui/Surfaces';
import { DatasetChecks } from '../DatasetChecks';
import { describeShare, FitChips, FixButton, type Finding } from '../DatasetStory';
import { ActionStart } from './ActionStart';
import { useActions, useDataHome, type QualityIssue, type SuggestedAction } from './homeQueries';
import { describeFix, lacksContact } from './homeWords';
import { SeverityChip } from './Summary';

function IssueRow({ id, issue, action, noContact }: { id: string; issue: QualityIssue; action?: SuggestedAction; noContact: boolean }) {
  return (
    <li className="quality-issue">
      <div className="issue-row"><strong>{issue.label}{issue.severity && <>{' '}<SeverityChip severity={issue.severity} /></>}</strong><span className="muted">{count(issue.count)} {issue.unit}, {percent(issue.share)}</span></div>
      <div className="meter" aria-hidden="true"><i style={{ width: `${Math.max(2, Math.round(issue.share * 100))}%` }} /></div>
      <div className="issue-row">
        <span className="issue-fix">Fix: {describeFix(issue.fixBy, noContact)}</span>
        {action && <ActionStart datasetId={id} action={action} />}
      </div>
    </li>
  );
}

function Issues({ id }: { id: string }) {
  const home = useDataHome(id);
  const actions = useActions(id).data?.actions ?? [];
  if (home.isPending) return <Skeleton label="Loading issues" />;
  if (home.isError) return <Card title="Issues"><p className="muted">The issue list is not ready yet. The checks below still work.</p></Card>;
  const { completeness, issues } = home.data.quality;
  return (
    <Card title="Issues" variant="elevated">
      <p className="muted">{percent(completeness)} of records complete. {home.data.quality.total && home.data.quality.total > issues.length ? `${home.data.quality.total} issues open; the ${issues.length} that matter most are below. ` : ''}Ranked by how much each gap matters, then by size.</p>
      {issues.length === 0 ? <p>No issues found.</p> : (
        <ul className="issue-list">
          {issues.map((i) => <IssueRow key={i.id} id={id} issue={i} action={actions.find((a) => a.id === i.actionId)} noContact={lacksContact(actions)} />)}
        </ul>
      )}
    </Card>
  );
}

export function listOtherFixes(issues: QualityIssue[], findings: Finding[][], tables: string[]): { dataset: string; finding: Finding }[] {
  const covered = new Set(issues.filter((i) => i.actionId).map((i) => `${i.dataset}:${i.column ?? ''}`));
  return findings.flatMap((list, n) => list
    .filter((f) => (f.fit?.template || f.fit?.goal) && !covered.has(`${tables[n]}:${f.column}`))
    .map((f) => ({ dataset: tables[n], finding: f })));
}

function useFamilyFindings(tables: string[]): Finding[][] {
  const api = useApi();
  const results = useQueries({
    queries: tables.map((t) => ({ queryKey: ['insights', t], queryFn: async () => readData(await api.GET('/datasets/{id}/insights', { params: { path: { id: t } } })) })),
  });
  return results.map((r) => r.data?.findings ?? []);
}

function OtherFixes({ issues, tables }: { issues: QualityIssue[]; tables: string[] }) {
  const fixes = listOtherFixes(issues, useFamilyFindings(tables), tables);
  if (fixes.length === 0) return null;
  return (
    <Card title="More fixes CEAP can run">
      <p className="muted">Issues in single tables that the list above does not cover yet, each with the cheapest fix.</p>
      <ul className="plain-list health-list" aria-label="More fixes">
        {fixes.map(({ dataset, finding }) => (
          <li key={`${dataset}:${finding.checkId}`} className="health-row">
            <p className="health-sentence">{finding.sentence ?? finding.explain}</p>
            <p className="muted">{readableName(dataset)}, {describeShare(finding.share).toLowerCase()}</p>
            <FitChips finding={finding} />
            {finding.fit && <p className="muted">{finding.fit.reason}</p>}
            <FixButton datasetId={dataset} finding={finding} />
          </li>
        ))}
      </ul>
    </Card>
  );
}

function FamilyFixes({ id }: { id: string }) {
  const home = useDataHome(id);
  if (!home.data) return null;
  return <OtherFixes issues={home.data.quality.issues} tables={home.data.family.tables.map((t) => t.dataset)} />;
}

export function Quality() {
  const { id = '' } = useParams();
  return (
    <div className="data-page">
      <PageHeader title="Quality" subtitle="What is missing or wrong, and who can fix it." />
      <Issues id={id} />
      <FamilyFixes id={id} />
      <DatasetChecks id={id} />
    </div>
  );
}
