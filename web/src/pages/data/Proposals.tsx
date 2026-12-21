import { useCreateMemo } from '../work/docQueries';
import { useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Banner, Card, describeProblem, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useBrief, useDecide, useProposals, type Claim, type GoalDecisionInput, type GoalProposal } from './briefQueries';
import type { components } from '../../api/schema';
import { plainWords } from '../../lib/plainWords';
import { NotReady } from './NotReady';
import { cadenceChoices, DECIDERS, DECISIONS, describeLimit, describeMode, describeOutcome, describeShared, PROPOSAL_STATES, SOURCES, startedTitles } from './proposalWords';

const PHONE = '(max-width: 599px)';

function isPhone(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(PHONE).matches;
}

function Section({ title, size, open, children }: { title: string; size: number; open: boolean; children: ReactNode }) {
  if (size === 0) return null;
  return <Fold title={`${title} (${size})`} open={open}>{children}</Fold>;
}

function Bullets({ title, items, open = false }: { title: string; items: string[]; open?: boolean }) {
  return (
    <Section title={title} size={items.length} open={open}>
      <ul className="plain-list">{items.map((t) => <li key={t}>{t}</li>)}</ul>
    </Section>
  );
}

function Saw({ proposal }: { proposal: GoalProposal }) {
  return (
    <Section title="What CEAP saw" size={proposal.saw.length} open={!isPhone()}>
      <ul className="plain-list">
        {proposal.saw.map((f) => <li key={f.text}>{plainWords(f.text)} <Chip tone={SOURCES[f.source]?.tone}>{SOURCES[f.source]?.label ?? f.source}</Chip></li>)}
      </ul>
    </Section>
  );
}

function Steps({ id, proposal }: { id: string; proposal: GoalProposal }) {
  const shared = describeShared(proposal);
  return (
    <>
      <span className="who">What CEAP would do</span>
      {proposal.actions.length === 0 ? <p className="muted">No suggested action serves this goal yet.</p> : (
        <ul className="plain-list">
          {proposal.actions.map((a) => (
            <li key={a.id}>
              <Link to={`/data/${id}/actions?why=${a.id}`}>{a.title}</Link>{a.cadence ? `, ${a.cadence}` : ''}<span className="muted">, {count(a.count)} {a.unit}</span>
              {a.note && <span className="muted step-note">{a.state === 'running' ? 'Running' : 'Runs'} {a.note}.</span>}
            </li>
          ))}
        </ul>
      )}
      {shared && <p className="muted">{shared}</p>}
    </>
  );
}

function Limits({ proposal }: { proposal: GoalProposal }) {
  if (proposal.limits.length === 0) return null;
  return (
    <>
      <span className="who">Your limits</span>
      <ul className="plain-list">
        {proposal.limits.map((l) => {
          const d = describeLimit(l);
          return <li key={l.text}>{l.text} <Chip tone={d.tone}>{d.label}</Chip>{d.reason && <span className="muted">, {d.reason}</span>}</li>;
        })}
      </ul>
    </>
  );
}

function Decisions({ proposal }: { proposal: GoalProposal }) {
  if (proposal.decisions.length === 0) return null;
  return (
    <Fold title={`Decisions (${proposal.decisions.length})`}>
      <ul className="value-list">
        {proposal.decisions.map((d) => {
          const started = startedTitles(d, proposal);
          return <li key={d.at + d.decision}><span>{DECISIONS[d.decision] ?? d.decision}{d.cadence ? `, ${d.cadence}` : ''}{started.length > 0 ? `, started ${started.join(', ')}` : ''}</span><span className="muted">{dateTime(d.at)}</span></li>;
        })}
      </ul>
    </Fold>
  );
}

function EditForm({ proposal, busy, onSave }: { proposal: GoalProposal; busy: boolean; onSave: (cadence: string) => void }) {
  const choices = cadenceChoices(proposal);
  const [cadence, setCadence] = useState(proposal.actions.find((a) => a.cadence)?.cadence ?? choices.find((c) => !c.breaks)?.value ?? 'weekly');
  return (
    <span className="proposal-edit">
      <label className="field inline">Run the campaign
        <select value={cadence} onChange={(e) => setCadence(e.target.value)}>
          {choices.map((c) => <option key={c.value} value={c.value} disabled={c.breaks !== undefined}>{c.breaks ? `${c.value} (breaks your limit "${c.breaks}")` : c.value}</option>)}
        </select>
      </label>
      <Button variant="outlined" disabled={busy} onClick={() => onSave(cadence)}>Save the edit</Button>
    </span>
  );
}

function ConfirmAccept({ busy, onYes, onCancel }: { busy: boolean; onYes: () => void; onCancel: () => void }) {
  return (
    <div className="proposal-buttons" role="group" aria-label="Confirm accept">
      <span>Accept this proposal?</span>
      <Button icon="check" disabled={busy} onClick={onYes}>Yes, accept</Button>
      <Button variant="text" disabled={busy} onClick={onCancel}>Cancel</Button>
    </div>
  );
}

function MakeMemo({ id, goal }: { id: string; goal: string }) {
  const create = useCreateMemo();
  const go = useNavigate();
  return <Button variant="text" disabled={create.isPending} onClick={() => create.mutate({ kind: 'goal', family: id, id: goal }, { onSuccess: (m) => go(`/reports/memos/${m.id}`) })}>Make a memo</Button>;
}

function DecideButtons({ id, proposal }: { id: string; proposal: GoalProposal }) {
  const decide = useDecide(id);
  const notify = useSnackbar();
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const send = (body: GoalDecisionInput) => decide.mutate(
    { goal: proposal.goal, body },
    { onSuccess: (p) => { notify(`${p.title}: ${(PROPOSAL_STATES[p.state] ?? PROPOSAL_STATES.open).label.toLowerCase()}`); setEditing(false); setConfirming(false); }, onError: (e) => notify(`Could not save the decision: ${describeProblem(e)}`) },
  );
  const busy = decide.isPending;
  const canAccept = proposal.accept.enabled && proposal.state !== 'accepted';
  const editable = proposal.actions.some((a) => a.kind === 'campaign');
  if (confirming) return <><Consequence proposal={proposal} /><ConfirmAccept busy={busy} onYes={() => send({ decision: 'accept' })} onCancel={() => setConfirming(false)} /></>;
  return (
    <>
      <Consequence proposal={proposal} />
      <div className="proposal-buttons">
        <Button icon="check" disabled={busy || !canAccept} onClick={() => setConfirming(true)}>Accept</Button>
        {editable && <Button variant="outlined" icon="edit" disabled={busy} onClick={() => setEditing(!editing)}>Edit</Button>}
        <Button variant="text" icon="close" disabled={busy || proposal.state === 'rejected'} onClick={() => send({ decision: 'reject' })}>Reject</Button>
        <MakeMemo id={id} goal={proposal.goal} />
        {editing && editable && <EditForm proposal={proposal} busy={busy} onSave={(cadence) => send({ decision: 'edit', cadence })} />}
      </div>
    </>
  );
}

function Consequence({ proposal }: { proposal: GoalProposal }) {
  return <p className={`proposal-consequence${proposal.accept.enabled ? '' : ' muted'}`}>{proposal.accept.text}</p>;
}

function relied(proposal: GoalProposal, contradicted: Claim[]): boolean {
  return contradicted.some((c) => proposal.claims?.includes(c.id));
}

export function ProposalCard({ id, proposal, contradicted = [] }: { id: string; proposal: GoalProposal; contradicted?: Claim[] }) {
  const source = SOURCES[proposal.source] ?? SOURCES.data;
  const state = PROPOSAL_STATES[proposal.state] ?? PROPOSAL_STATES.open;
  const wrong = relied(proposal, contradicted);
  const title = <>{proposal.title} <Chip tone={source.tone}>{source.label}</Chip> <Chip tone={state.tone}>{state.label}</Chip>{wrong && <> <Chip tone="error">Relies on a contradicted statement</Chip></>}</>;
  return (
    <li className={`proposal-card ${proposal.state}`}>
      <Card title={title} label={proposal.title}>
        {proposal.summary && <p className="verdict">{proposal.summary}</p>}
        <Steps id={id} proposal={proposal} />
        <span className="who">Who decides</span>
        <p>{DECIDERS[proposal.expected.decider] ?? proposal.expected.decider}.{!proposal.summary && ` ${proposal.expected.text}`}</p>
        <p className="muted">Outcome: {describeOutcome(proposal)}</p>
        <Limits proposal={proposal} />
        <Bullets title="Questions only you can answer" items={proposal.questions} open />
        <Saw proposal={proposal} />
        <Bullets title="Risks" items={proposal.risks} />
        <Bullets title="What CEAP assumes" items={proposal.assumptions} />
        <DecideButtons id={id} proposal={proposal} />
        <Decisions proposal={proposal} />
      </Card>
    </li>
  );
}

function Contradicted({ claims }: { claims: Claim[] }) {
  if (claims.length === 0) return null;
  return (
    <Banner tone="error" icon="error">
      {claims.length === 1 ? 'The data contradicts one statement of your notes. ' : `The data contradicts ${count(claims.length)} statements of your notes. `}
      CEAP keeps the data&apos;s reading on every proposal that relies on it.
      <ul className="plain-list">{claims.map((c) => <li key={c.id}>&ldquo;{c.sentence}&rdquo; The data: {c.check.detail}.</li>)}</ul>
    </Banner>
  );
}

type DataProposals = components['schemas']['DataProposals'];
type BusinessList = NonNullable<DataProposals['business']>;

/** BusinessPointer names the business actions CEAP made from the data, so a page with no goal from your notes still says what CEAP proposes. */
export function BusinessPointer({ id, business = [] }: { id: string; business?: BusinessList }) {
  if (business.length === 0) return <p className="muted">CEAP has no goal to propose for this data yet.</p>;
  return (
    <Card title="What CEAP proposes from the data" label="What CEAP proposes from the data">
      <p>No goal comes from your notes yet. CEAP made {business.length === 1 ? 'one business action' : `${count(business.length)} business actions`} from the data:</p>
      <ol className="plain-list">
        {business.map((a) => <li key={a.id}><Link to={`/data/${id}/actions?why=${a.id}`}>{plainWords(a.title)}</Link></li>)}
      </ol>
    </Card>
  );
}

function ProposalList({ id, proposals, business, contradicted }: { id: string; proposals: GoalProposal[]; business?: BusinessList; contradicted: Claim[] }) {
  if (proposals.length === 0) return <BusinessPointer id={id} business={business} />;
  return <ol className="proposal-list">{proposals.map((x) => <ProposalCard key={x.goal} id={id} proposal={x} contradicted={contradicted} />)}</ol>;
}

function Reading({ state }: { state: string }) {
  return state === 'reading' ? <Banner tone="info" icon="schedule">CEAP is still reading your notes. These proposals may change.</Banner> : null;
}

/** TallyLine says where the family's actions stand, in the one sentence every page reads. */
export function TallyLine({ text }: { text?: string }) {
  return text ? <p className="action-tally">{text}</p> : null;
}

export function Proposals() {
  const { id = '' } = useParams();
  const proposals = useProposals(id);
  const brief = useBrief(id);
  if (proposals.isPending) return <Skeleton label="Loading the proposals" />;
  if (proposals.isError) return <div className="data-page proposals"><PageHeader title="Proposals" /><NotReady titled failed what="Proposals" error={proposals.error} onRetry={() => void proposals.refetch()} reason={`Could not load the proposals: ${describeProblem(proposals.error)}`} /></div>;
  const p = proposals.data;
  const contradicted = (brief.data?.claims ?? []).filter((c) => c.check.result === 'contradicted');
  return (
    <div className="data-page proposals">
      <PageHeader title="Proposals" subtitle={describeMode(p.mode)} actions={<Link to={`/data/${id}/brief`}>{p.mode === 'brief' ? 'Edit your notes' : 'Write your notes'}</Link>} />
      <Reading state={p.state} />
      <TallyLine text={p.tally?.text} />
      <Contradicted claims={contradicted} />
      <ProposalList id={id} proposals={p.proposals} business={p.business} contradicted={contradicted} />
    </div>
  );
}
