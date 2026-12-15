import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Banner, Card, describeProblem, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useDecide, useProposals, type GoalDecisionInput, type GoalProposal } from './briefQueries';
import { DECIDERS, DECISIONS, describeMode, describeOutcome, PROPOSAL_STATES, SOURCES } from './proposalWords';

function Bullets({ title, items }: { title: string; items: string[] }) {
  if (items.length === 0) return null;
  return (
    <>
      <span className="who">{title}</span>
      <ul className="plain-list">{items.map((t) => <li key={t}>{t}</li>)}</ul>
    </>
  );
}

function Saw({ proposal }: { proposal: GoalProposal }) {
  if (proposal.saw.length === 0) return null;
  return (
    <>
      <span className="who">What CEAP saw</span>
      <ul className="plain-list">
        {proposal.saw.map((f) => <li key={f.text}>{f.text} <Chip tone={SOURCES[f.source]?.tone}>{SOURCES[f.source]?.label ?? f.source}</Chip></li>)}
      </ul>
    </>
  );
}

function Steps({ id, proposal }: { id: string; proposal: GoalProposal }) {
  return (
    <>
      <span className="who">What CEAP would do</span>
      {proposal.actions.length === 0 ? <p className="muted">No suggested action serves this goal yet.</p> : (
        <ul className="plain-list">
          {proposal.actions.map((a) => (
            <li key={a.id}><Link to={`/data/${id}/actions?why=${a.id}`}>{a.title}</Link>{a.cadence ? `, run ${a.cadence}` : ''}<span className="muted">, {count(a.count)} {a.unit}</span></li>
          ))}
        </ul>
      )}
    </>
  );
}

function Limits({ proposal }: { proposal: GoalProposal }) {
  if (proposal.limits.length === 0) return null;
  return (
    <>
      <span className="who">Your limits</span>
      <ul className="plain-list">
        {proposal.limits.map((l) => <li key={l.text}>{l.text} <Chip tone={l.enforced ? 'success' : 'warning'}>{l.enforced ? 'Applied' : 'Cannot apply yet'}</Chip>{l.reason && <span className="muted">, {l.reason}</span>}</li>)}
      </ul>
    </>
  );
}

function Decisions({ proposal }: { proposal: GoalProposal }) {
  if (proposal.decisions.length === 0) return null;
  return (
    <Fold title={`Decisions (${proposal.decisions.length})`}>
      <ul className="value-list">
        {proposal.decisions.map((d) => (
          <li key={d.at + d.decision}><span>{DECISIONS[d.decision] ?? d.decision}{d.cadence ? `, ${d.cadence}` : ''}{d.started ? `, started ${d.started.join(', ')}` : ''}</span><span className="muted">{dateTime(d.at)}</span></li>
        ))}
      </ul>
    </Fold>
  );
}

function DecideButtons({ id, proposal }: { id: string; proposal: GoalProposal }) {
  const decide = useDecide(id);
  const notify = useSnackbar();
  const [editing, setEditing] = useState(false);
  const [cadence, setCadence] = useState(proposal.actions.find((a) => a.cadence)?.cadence ?? 'weekly');
  const send = (body: GoalDecisionInput) => decide.mutate(
    { goal: proposal.goal, body },
    { onSuccess: (p) => { notify(`${p.title}: ${(PROPOSAL_STATES[p.state] ?? PROPOSAL_STATES.open).label.toLowerCase()}`); setEditing(false); }, onError: (e) => notify(`Could not save the decision: ${describeProblem(e)}`) },
  );
  const busy = decide.isPending;
  return (
    <div className="proposal-buttons">
      <Button icon="check" disabled={busy || proposal.state === 'accepted'} onClick={() => send({ decision: 'accept' })}>Accept</Button>
      <Button variant="outlined" icon="edit" disabled={busy} onClick={() => setEditing(!editing)}>Edit</Button>
      <Button variant="text" icon="close" disabled={busy || proposal.state === 'rejected'} onClick={() => send({ decision: 'reject' })}>Reject</Button>
      {editing && (
        <span className="proposal-edit">
          <label className="field inline">Run campaigns
            <select value={cadence} onChange={(e) => setCadence(e.target.value)}>
              <option value="daily">daily</option>
              <option value="weekly">weekly</option>
            </select>
          </label>
          <Button variant="outlined" disabled={busy} onClick={() => send({ decision: 'edit', cadence })}>Save the edit</Button>
        </span>
      )}
    </div>
  );
}

export function ProposalCard({ id, proposal }: { id: string; proposal: GoalProposal }) {
  const source = SOURCES[proposal.source] ?? SOURCES.data;
  const state = PROPOSAL_STATES[proposal.state] ?? PROPOSAL_STATES.open;
  const title = <>{proposal.title} <Chip tone={source.tone}>{source.label}</Chip> <Chip tone={state.tone}>{state.label}</Chip></>;
  return (
    <li className={`proposal-card ${proposal.state}`}>
      <Card title={title} label={proposal.title}>
        {proposal.summary && <p className="verdict">{proposal.summary}</p>}
        <Saw proposal={proposal} />
        <Steps id={id} proposal={proposal} />
        <span className="who">Who decides</span>
        <p>{DECIDERS[proposal.expected.decider] ?? proposal.expected.decider}.{!proposal.summary && ` ${proposal.expected.text}`}</p>
        <p className="muted">Outcome: {describeOutcome(proposal)}</p>
        <Bullets title="Risks" items={proposal.risks} />
        <Bullets title="Questions only you can answer" items={proposal.questions} />
        <Limits proposal={proposal} />
        <Bullets title="What CEAP assumes" items={proposal.assumptions} />
        <DecideButtons id={id} proposal={proposal} />
        <Decisions proposal={proposal} />
      </Card>
    </li>
  );
}

export function Proposals() {
  const { id = '' } = useParams();
  const proposals = useProposals(id);
  if (proposals.isPending) return <Skeleton label="Loading the proposals" />;
  if (proposals.isError) return <Banner tone="error" icon="error">Could not load the proposals: {describeProblem(proposals.error)}</Banner>;
  const p = proposals.data;
  return (
    <div className="data-page proposals">
      <PageHeader title="Proposals" subtitle={describeMode(p.mode)} actions={<Link to={`/data/${id}/brief`}>{p.mode === 'brief' ? 'Edit the brief' : 'Write a brief'}</Link>} />
      {p.state === 'reading' && <Banner tone="info" icon="schedule">CEAP is still reading the brief. These proposals may change.</Banner>}
      {p.proposals.length === 0 ? <p className="muted">CEAP has no goal to propose for this data yet.</p> : (
        <ol className="proposal-list">{p.proposals.map((x) => <ProposalCard key={x.goal} id={id} proposal={x} />)}</ol>
      )}
    </div>
  );
}
