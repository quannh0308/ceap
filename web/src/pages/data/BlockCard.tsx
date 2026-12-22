import { Link } from 'react-router-dom';
import { relative } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useApprove, useBlockOutput } from './recipeQueries';
import {
  BLOCK_ROLES, BLOCK_TITLES, STATE_TONES, costWords, countWords, plainSentence, rejectWords, sourceWords, timeWords, whenWords,
  type BlockName, type BlockView,
} from './recipeWords';

export interface BlockCardProps {
  family: string;
  recipeId: string;
  block: BlockName;
  view: BlockView;
  source?: string;
  sentence?: string;
  next?: Date;
  nextWords?: string;
  swappable: boolean;
  approve: boolean;
  me: string[];
}

function FilterReasons({ family, recipeId, view }: { family: string; recipeId: string; view: BlockView }) {
  const rejected = view.block?.rejected ?? 0;
  const output = useBlockOutput(family, recipeId, view.run?.runId, 'filter', rejected > 0);
  const data = (output.data as { data?: { rejectedBy?: Record<string, number> } } | undefined)?.data;
  const words = rejectWords(data?.rejectedBy);
  if (rejected === 0) return null;
  return <p className="block-reasons">{words ? `Left out: ${words}.` : 'Reading why units were left out.'}</p>;
}

function ApproveSend({ family, recipeId, view }: { family: string; recipeId: string; view: BlockView }) {
  const approve = useApprove(family, recipeId);
  const runId = view.run?.runId;
  if (view.state !== 'waiting for approval' || !runId) return null;
  return (
    <div className="block-approve">
      <p>Waiting for your approval before CEAP sends this list.</p>
      <Button variant="tonal" onClick={() => approve.mutate(runId)} disabled={approve.isPending}>Approve and send</Button>
      {approve.isError && <p role="alert" className="block-error">{approve.error.message}</p>}
      {approve.isSuccess && <p role="status">Approved. CEAP sends the list now.</p>}
    </div>
  );
}

function BlockTimes({ view, next, nextWords }: { view: BlockView; next?: Date; nextWords?: string }) {
  const last = view.run?.startedAt;
  return (
    <p className="block-times">
      <span>{last ? `Last run ${relative(last)}${view.run?.mode === 'practice' ? ', practice' : ''}` : 'Not run yet'}</span>
      <span>{next ? `Next ${whenWords(next)}` : `Next: ${nextWords ?? 'when you start it'}`}</span>
    </p>
  );
}

/** BlockCard is one block of a recipe chain: who fills it, its state, its last and next run, cost, counts and output. */
function stateLabel(view: BlockView): string {
  return view.state[0].toUpperCase() + view.state.slice(1);
}

export function BlockCard({ family, recipeId, block, view, source, sentence, next, nextWords, swappable, approve, me }: BlockCardProps) {
  const open = `/data/${family}/recipes/${recipeId}?block=${block}`;
  const facts = [costWords(view.block), timeWords(view.block), countWords(view.block)].filter(Boolean).join(' · ');
  const said = [view.block?.sentence, sentence, BLOCK_ROLES[block]].find(Boolean);
  return (
    <li className={`block-card block-${view.state.replace(/ /g, '-')}`} aria-label={`${BLOCK_TITLES[block]} block`}>
      <header className="block-head">
        <h4 className="block-name">{BLOCK_TITLES[block]}</h4>
        <Chip tone={STATE_TONES[view.state]}>{stateLabel(view)}</Chip>
        {view.state === 'passed' && view.block?.verdict === 'lost' && <Chip tone="warning">Worse than the baseline</Chip>}
      </header>
      <p className="block-source"><Chip>{sourceWords(source)}</Chip></p>
      <p className="block-sentence">{plainSentence(said ?? '', me)}</p>
      {view.reason && <p className="block-error">{plainSentence(view.reason, me)}</p>}
      {block === 'filter' && <FilterReasons family={family} recipeId={recipeId} view={view} />}
      <BlockTimes view={view} next={next} nextWords={nextWords} />
      {facts && <p className="block-facts">{facts}</p>}
      {approve && <ApproveSend family={family} recipeId={recipeId} view={view} />}
      <p className="block-links">
        <Link to={open}>{swappable ? 'Open or change' : 'Open'}</Link>
      </p>
    </li>
  );
}
