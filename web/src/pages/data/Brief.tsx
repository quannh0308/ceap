import { useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Banner, Card, describeProblem, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useBrief, useSaveBrief, type Claim, type DataBrief } from './briefQueries';
import { BRIEF_EXAMPLE, countClaims, describeMode, describeNumbers, KINDS, limitVerdict, VERDICTS } from './proposalWords';

const MAX_CHARS = 4000;

function BriefEditor({ id, brief }: { id: string; brief: DataBrief }) {
  const [text, setText] = useState(brief.text ?? '');
  const save = useSaveBrief(id);
  const notify = useSnackbar();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(text, { onSuccess: () => notify('Notes saved. CEAP is checking them against the data.'), onError: (err) => notify(`Could not save your notes: ${describeProblem(err)}`) });
  };
  return (
    <Card title="Your notes" label="Your notes">
      <p className="muted">Write what the data means, what you want and what CEAP must not do. CEAP turns each sentence into a statement and checks it against the data.</p>
      <form onSubmit={submit} className="brief-form">
        <label className="field">
          Your notes
          <textarea value={text} maxLength={MAX_CHARS} rows={6} placeholder={BRIEF_EXAMPLE} onChange={(e) => setText(e.target.value)} />
        </label>
        <div className="brief-form-row">
          <span className="muted">{text.length} of {MAX_CHARS} characters</span>
          <Button type="submit" icon="check" disabled={save.isPending || text.trim() === ''}>{save.isPending ? 'Saving\u2026' : 'Save and check'}</Button>
        </div>
      </form>
    </Card>
  );
}

function ClaimRow({ claim }: { claim: Claim }) {
  const verdict = claim.kind === 'limit' ? limitVerdict(claim) : (VERDICTS[claim.check.result] ?? VERDICTS.cannot_test);
  const numbers = describeNumbers(claim);
  return (
    <li className={`claim ${claim.check.result}`}>
      <div className="claim-head">
        <span className="who">{KINDS[claim.kind] ?? claim.kind}</span>
        <Chip tone={verdict.tone}>{verdict.label}</Chip>
      </div>
      <blockquote className="claim-sentence">{claim.sentence}</blockquote>
      <p className="claim-detail">The data: {claim.check.detail}.</p>
      {numbers && <p className="muted claim-numbers">{numbers}</p>}
      {claim.check.sql && (
        <Fold title="How CEAP checked">
          <pre className="claim-sql">{claim.check.sql}</pre>
        </Fold>
      )}
    </li>
  );
}

function Claims({ brief }: { brief: DataBrief }) {
  if (brief.state === 'reading') return <Banner tone="info" icon="schedule">CEAP is reading your notes and checking them against the data.</Banner>;
  if (brief.state === 'failed') return <Banner tone="error" icon="error">CEAP could not read your notes: {brief.reason ?? 'unknown error'}.</Banner>;
  if (brief.claims.length === 0) return null;
  return (
    <Card title="What CEAP took from it" label="Statements">
      <p className="muted">{countClaims(brief.claims)}. A contradicted statement does not change how CEAP reads the data.</p>
      <ul className="claim-list">{brief.claims.map((c) => <ClaimRow key={c.id} claim={c} />)}</ul>
    </Card>
  );
}

function Versions({ brief }: { brief: DataBrief }) {
  if (brief.versions.length < 2) return null;
  return (
    <Fold title={`Earlier versions (${brief.versions.length - 1})`}>
      <ul className="value-list">
        {brief.versions.slice(0, -1).reverse().map((v) => <li key={v.version}><span>Version {v.version}</span><span className="muted">{dateTime(v.savedAt)}, {v.chars} characters</span></li>)}
      </ul>
    </Fold>
  );
}

export function Brief() {
  const { id = '' } = useParams();
  const brief = useBrief(id);
  if (brief.isPending) return <Skeleton label="Loading your notes" />;
  if (brief.isError) return <Banner tone="error" icon="error">Could not load your notes: {describeProblem(brief.error)}</Banner>;
  const b = brief.data;
  return (
    <div className="data-page brief">
      <PageHeader title="Your notes" subtitle={describeMode(b.mode)} actions={<Link to={`/data/${id}/proposals`}>See the proposals</Link>} />
      <BriefEditor key={b.version ?? 0} id={id} brief={b} />
      <Claims brief={b} />
      <Versions brief={b} />
    </div>
  );
}
