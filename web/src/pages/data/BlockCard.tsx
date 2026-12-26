import { Link } from 'react-router-dom';
import { relative } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useApprove, useBlockOutput } from './recipeQueries';
import {
  BLOCK_TITLES, blockRole, chipOf, unitsOf, STATE_TONES, blockFacts, plainSentence, rejectWords, sourceWords, whenWords,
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
  units?: string;
}

function FilterReasons({ family, recipeId, view, units }: { family: string; recipeId: string; view: BlockView; units?: string }) {
  const rejected = view.block?.rejected ?? 0;
  const output = useBlockOutput(family, recipeId, view.run?.runId, 'filter', rejected > 0);
  const data = (output.data as { data?: { rejectedBy?: Record<string, number> } } | undefined)?.data;
  const words = rejectWords(data?.rejectedBy);
  if (rejected === 0) return null;
  return <p className="block-reasons">{words ? `Left out: ${words}.` : `Reading why ${unitsOf(undefined, units)} were left out.`}</p>;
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

/** lastRunWords says when a block last ran, whether it was practice, and when a stopped run stopped. */
function lastRunWords(view: BlockView): string {
  const last = view.run?.startedAt;
  if (!last) return 'Not run yet';
  const ended = view.state === 'stopped' ? view.run?.endedAt : undefined;
  return `Last run ${relative(last)}${view.run?.mode === 'practice' ? ', practice' : ''}${ended ? `, stopped ${relative(ended)}` : ''}`;
}

function BlockTimes({ view, next, nextWords }: { view: BlockView; next?: Date; nextWords?: string }) {
  return (
    <p className="block-times">
      <span>{lastRunWords(view)}</span>
      <span>{next ? `Next ${whenWords(next)}` : `Next: ${nextWords ?? 'when you start it'}`}</span>
    </p>
  );
}

/** BlockCard is one block of a recipe chain: who fills it, its state, its last and next run, cost, counts and output. */
function stateLabel(view: BlockView): string {
  return view.state[0].toUpperCase() + view.state.slice(1);
}

/** blockSaid is what a block card says: a block that ran says its own result, and only a block that has not run says
 * what the recipe asks of it. */
function blockSaid(view: BlockView, block: BlockName, sentence?: string, units?: string): string {
  if (view.block && view.state !== 'failed') return view.block.sentence || 'It ran but wrote no result.';
  return sentence || blockRole(block, undefined, units);
}

function StateChips({ view }: { view: BlockView }) {
  if (view.state !== 'passed' || !view.block) return <Chip tone={STATE_TONES[view.state]}>{stateLabel(view)}</Chip>;
  const chip = chipOf(view.block.state, view.block.verdict);
  return <Chip tone={chip.tone}>{chip.label}</Chip>;
}

export function BlockCard({ family, recipeId, block, view, source, sentence, next, nextWords, swappable, approve, me, units }: BlockCardProps) {
  const open = `/data/${family}/recipes/${recipeId}?block=${block}`;
  const facts = blockFacts(view.block);
  return (
    <li className={`block-card block-${view.state.replace(/ /g, '-')}`} aria-label={`${BLOCK_TITLES[block]} block`}>
      <header className="block-head">
        <h4 className="block-name">{BLOCK_TITLES[block]}</h4>
        <StateChips view={view} />
      </header>
      <p className="block-source"><Chip>{sourceWords(source)}</Chip></p>
      <p className="block-sentence">{plainSentence(blockSaid(view, block, sentence, units), me)}</p>
      {view.reason && <p className="block-error">{plainSentence(view.reason, me)}</p>}
      {block === 'filter' && <FilterReasons family={family} recipeId={recipeId} view={view} units={units} />}
      <BlockTimes view={view} next={next} nextWords={nextWords} />
      {facts && <p className="block-facts">{facts}</p>}
      {approve && <ApproveSend family={family} recipeId={recipeId} view={view} />}
      <p className="block-links">
        <Link to={open}>{swappable ? 'Open or change' : 'Open'}</Link>
        {(view.block?.logs ?? []).map((l) => <a key={l.url} href={l.url} target="_blank" rel="noreferrer">{l.label}</a>)}
      </p>
    </li>
  );
}
