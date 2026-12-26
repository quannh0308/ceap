import { Link, useParams, useSearchParams } from 'react-router-dom';
import type { components } from '../../api/schema';
import { money } from '../../lib/format';
import { lower } from '../../lib/words';
import { VERDICT_WORDS } from '../work/ModelViewPage';
import { Button } from '../../ui/Button';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { BlockCard } from './BlockCard';
import { BlockDetail } from './RecipeBlock';
import { PickedLists } from './PickedLists';
import { useAccept, useRollback, useStartExperiment, useStartRecipeRun } from './recipeQueries';
import {
  BLOCK_TITLES, CHAINS, chainsOf, isFinder, blockSettings, isSwappable, liveVersion, modelWords, moveLine, newestVersion, nextRun, personWords, pipelineLink, proposedVersion,
  purposeWords, runsOf, scheduleOf, scheduleWords, settingsDiff, shortDay, viewBlock,
  type BlockName, type ChainName, type RecipeDetail, type RecipeJson, type RecipeVersionInfo,
} from './recipeWords';
import { useRecipe, useRecipeUnits } from './recipeQueries';
import { useSession } from '../../auth/session';
import { readClaims } from '../../lib/access';
import '../../styles/recipes.css';

interface PageProps {
  family: string;
  recipeId: string;
  detail: RecipeDetail;
  me: string[];
}

function useMe(): string[] {
  const claims = readClaims(useSession().idToken);
  return [claims.email, claims.username, claims.sub].filter((v): v is string => !!v);
}

/** liveWords says the live pointer; after an auto-promotion it names who accepted the version and when the newer model
 * passed its bar, as Changes does. */
function liveWords(d: RecipeDetail, me: string[]): string {
  if (!d.live) return d.state ?? 'Not live yet: it runs only after you accept it.';
  if (d.state && !d.state.startsWith('Live: version')) return d.state;
  const verdict = d.state?.replace(/^Live: version [^.]*\.\s*/, '') ?? '';
  return [pointerWords(d, me), verdict].filter(Boolean).join('. ');
}

function pointerWords(d: RecipeDetail, me: string[]): string {
  if (!d.live) return '';
  const live = d.live;
  if (!/^auto/.test(live.acceptedBy)) {
    return `Live: version ${live.recipeVersion}, ${modelWords(live.modelVersion)}, accepted ${shortDay(live.acceptedAt)} by ${personWords(live.acceptedBy, me)}`;
  }
  const accept = [...d.moves].sort((a, b) => b.at.localeCompare(a.at)).find((m) => m.kind === 'accept' && m.to.recipeVersion === live.recipeVersion);
  const who = accept ? `, accepted ${shortDay(accept.at)} by ${personWords(accept.by, me)}` : '';
  return `Live: version ${live.recipeVersion}${who}; ${modelWords(live.modelVersion)} since ${shortDay(live.acceptedAt)}, when a new run passed its bar again`;
}

function summaryWords(r: RecipeJson, d: RecipeDetail, units: string): string {
  const send = d.words.find((w) => w.block === 'send')?.sentence;
  return [purposeWords(r.purpose, r.unit?.kind), r.unit?.kind ? units : '', send].filter(Boolean).join(' · ');
}

function changedLines(detail: RecipeDetail, next: RecipeVersionInfo): string[] {
  const live = liveVersion(detail);
  if (!live) return [];
  return (Object.keys(BLOCK_TITLES) as BlockName[]).flatMap((b) =>
    settingsDiff(blockSettings(live, b).settings, blockSettings(next, b).settings).map((l) => `${BLOCK_TITLES[b]}, ${l}`));
}

function ProposalActions({ family, recipeId, detail, next }: PageProps & { next: RecipeVersionInfo }) {
  const accept = useAccept(family, recipeId);
  const experiment = useStartExperiment(family, recipeId);
  const error = accept.error ?? experiment.error;
  return (
    <span className="recipe-actions">
      {detail.live && <Button variant="text" onClick={() => experiment.mutate(next.version)} disabled={experiment.isPending}>Test it first</Button>}
      <Button variant="tonal" onClick={() => accept.mutate({ recipeVersion: next.version })} disabled={accept.isPending}>{`Accept version ${next.version}`}</Button>
      {error && <span role="alert">{error.message}</span>}
      {experiment.isSuccess && <span role="status">The test started. Its result shows in Try a change.</span>}
    </span>
  );
}

function Proposal(props: PageProps) {
  const { detail, me } = props;
  const next = proposedVersion(detail);
  if (!next) return null;
  const changed = changedLines(detail, next);
  return (
    <Banner tone="info" icon="info" action={<ProposalActions {...props} next={next} />}>
      <p>{`Version ${next.version} waits for Accept. Made ${shortDay(next.at)} by ${personWords(next.madeBy, me)}.`}</p>
      {changed.length > 0 && <ul className="recipe-diff">{changed.map((c) => <li key={c}>{c}</li>)}</ul>}
    </Banner>
  );
}

function canRun(chain: ChainName, detail: RecipeDetail): chain is 'train' | 'score' {
  if (isFinder(detail.recipe as RecipeJson)) return false;
  return chain === 'train' || (chain === 'score' && !!detail.live);
}

function RunButton({ family, recipeId, detail, chain }: PageProps & { chain: ChainName }) {
  const start = useStartRecipeRun(family, recipeId);
  if (!canRun(chain, detail)) return null;
  const recipeVersion = newestVersion(detail);
  return (
    <span className="recipe-actions">
      <Button variant="text" onClick={() => start.mutate({ flow: chain, mode: chain === 'score' ? 'practice' : 'run', recipeVersion })} disabled={start.isPending}>
        {chain === 'score' ? 'Practice run' : 'Run now'}
      </Button>
      {start.isError && <span role="alert" className="block-error">{start.error.message}</span>}
      {start.isSuccess && <span role="status">Started.</span>}
    </span>
  );
}

/** chainTimes says when a chain's blocks run next: a draft waits for Accept, and an experiment runs when started. */
function chainTimes(detail: RecipeDetail, chain: string, schedule: string): { next?: Date; nextWords?: string } {
  if (chain === 'experiment') return {};
  if (!detail.live) return { nextWords: 'runs only after you accept it' };
  return { next: nextRun(schedule, new Date()), nextWords: schedule === 'on_new_version' ? 'on the next new version of the data' : undefined };
}

function Chain({ family, recipeId, detail, chain, me }: PageProps & { chain: (typeof CHAINS)[number] }) {
  const recipe = detail.recipe as RecipeJson;
  const units = useRecipeUnits(family, recipeId, recipe.unit?.kind);
  const schedule = scheduleOf(recipe, chain.flow);
  const { next, nextWords } = chainTimes(detail, chain.chain, schedule);
  if (chain.chain === 'events' && runsOf(detail.runs, 'events').length === 0) return null;
  const when = chain.chain === 'experiment' ? 'when you test a change' : chain.chain === 'events' ? 'on each event' : scheduleWords(schedule);
  return (
    <section className="recipe-chain" aria-label={`${chain.title} chain`}>
      <header className="recipe-chain-head">
        <h3>{`${chain.title}, ${when}`}</h3>
        <span className="recipe-actions">
          {(runsOf(detail.runs, chain.flow).some((r) => r.mode !== 'single') || nextRun(schedule, new Date())) && <Link to={pipelineLink(family, chain.chain, recipeId)}>See it on the Pipeline tab</Link>}
          <RunButton family={family} recipeId={recipeId} detail={detail} me={[]} chain={chain.chain} />
        </span>
      </header>
      <ol className="block-chain">
        {chain.blocks.map((b) => (
          <BlockCard key={b} family={family} recipeId={recipeId} block={b} view={viewBlock(detail.runs, chain.flow, b, chain.blocks)}
            source={recipe.blocks?.[b]?.source} sentence={detail.words.find((w) => w.block === b)?.sentence}
            next={next} nextWords={nextWords} swappable={isSwappable(recipe.purpose, b)} approve={b === 'send'} me={me} units={units} />
        ))}
      </ol>
    </section>
  );
}

function Changes({ family, recipeId, detail, me }: PageProps) {
  const rollback = useRollback(family, recipeId);
  const moves = [...detail.moves].sort((a, b) => b.at.localeCompare(a.at));
  return (
    <Card title="Changes" label="Changes">
      {moves.length === 0 && <p className="muted">No change yet. The first Accept makes this recipe live.</p>}
      <ul className="recipe-moves">
        {moves.map((m, i) => {
          const line = moveLine(m, i === 0, me);
          const back = line.back;
          return (
            <li key={`${m.at}-${m.kind}`}>
              <span>{line.text}</span>
              {back && <Button variant="text" onClick={() => rollback.mutate({ recipeVersion: back.recipeVersion, modelVersion: back.modelVersion })} disabled={rollback.isPending}>{back.label}</Button>}
            </li>
          );
        })}
      </ul>
      {rollback.isError && <p role="alert">{rollback.error.message}</p>}
      {rollback.isSuccess && <p role="status">Rolled back. The next run uses the earlier version.</p>}
    </Card>
  );
}

type Backend = components['schemas']['RecipeBackend'];
type Candidate = components['schemas']['RecipeCandidate'] & { verdict?: components['schemas']['ModelViewVerdict'] };

const LEARNER_WORDS: Record<string, string> = {
  xgboost: 'boosted trees', embed_xgboost: 'boosted trees fed a reading of the text, images or video', finetune: 'a fine-tuned network',
  kmeans: 'groups of like rows', embed_kmeans: 'groups from a reading of the text, images or video', app: 'your own model app',
};
const BACKEND_WORDS: Record<string, string> = { glue: "CEAP's built-in trainer", sagemaker: 'a managed training job' };
const CANDIDATE_WORDS: Record<string, string> = {
  fit: 'trained, not judged yet', passed: 'passed its checks', failed: 'failed', won: 'won', lost: 'passed but lost to the winner', not_judged: 'not judged',
};

const wordOf = (words: Record<string, string>, term: string) => words[term] ?? lower(term);
const learnerOn = (c: Candidate) => `${wordOf(LEARNER_WORDS, c.learner)} on ${wordOf(BACKEND_WORDS, c.backend)}`;

function verdictOf(c: Candidate): string | undefined {
  if (c.verdict?.text) return c.verdict.text;
  return c.verdict?.state ? VERDICT_WORDS[c.verdict.state]?.toLowerCase() : undefined;
}

export function candidateLine(c: Candidate): string {
  const cost = c.costUsd != null ? `cost ${money(c.costUsd)}` : undefined;
  return [`${learnerOn(c)}: ${wordOf(CANDIDATE_WORDS, c.status)}`, c.reason, verdictOf(c), cost].filter((p): p is string => !!p).map((p) => p.replace(/\.$/, '')).join('; ');
}

function winnerWords(b: Backend): string {
  const won = b.candidates.find((c) => c.id === b.winner || c.status === 'won');
  if (won) return `The winner is ${learnerOn(won)}.`;
  return b.candidates.length > 0 ? 'No candidate won, so the live model stays.' : '';
}

export const CHOICE_NOT_YET = 'Not recorded yet: this recipe has not trained, so no learner, trainer, split or winner exists.';
export const CHOICE_NOT_KEPT = 'Not recorded: its last train run kept no training choice (which learners ran, on which trainer and split, how each did against the baseline and which won).';

/** TrainingChoice says which learners the last train run tried, on which trainer and split, how each did against the baseline, and which won. */
export function TrainingChoice({ backend, trained }: { backend?: Backend; trained: boolean }) {
  if (!backend) {
    return (
      <Card title="How it learns" label="How it learns">
        <p className="muted">{trained ? CHOICE_NOT_KEPT : CHOICE_NOT_YET}</p>
      </Card>
    );
  }
  const lead = backend.rule === 'refused' ? `CEAP refused to train it: ${backend.why}` : backend.why;
  return (
    <Card title="How it learns" label="How it learns">
      <p>{lead}{backend.split ? ` It splits the rows by ${backend.split}.` : ''}</p>
      {backend.candidates.length > 0 && <ul className="plain-list">{backend.candidates.map((c) => <li key={c.id}>{candidateLine(c)}</li>)}</ul>}
      {backend.rule !== 'refused' && <p>{winnerWords(backend)}</p>}
    </Card>
  );
}

function RecipeTraining({ detail }: { detail: RecipeDetail }) {
  if (isFinder(detail.recipe as RecipeJson)) return null;
  return <TrainingChoice backend={detail.backend} trained={!!detail.live || runsOf(detail.runs, 'train').length > 0} />;
}

function RecipeView(props: PageProps) {
  const { family, recipeId, detail, me } = props;
  const [params] = useSearchParams();
  const recipe = detail.recipe as RecipeJson;
  const open = params.get('block') as BlockName | null;
  const units = useRecipeUnits(family, recipeId, recipe.unit?.kind);
  return (
    <div className="recipe-page">
      <PageHeader title={recipe.title ?? recipeId} subtitle={liveWords(detail, me)}>
        <p className="recipe-summary">{summaryWords(recipe, detail, units)}</p>
        <Link to={`/data/${family}/recipes`} className="back-link">All recipes</Link>
      </PageHeader>
      {(detail.checks ?? []).length > 0 && (
        <Card label="CEAP's check of this recipe" title="This recipe cannot work as its title says">
          <ul>{(detail.checks ?? []).map((c) => <li key={c}>{c}</li>)}</ul>
        </Card>
      )}
      <Proposal {...props} />
      <RecipeTraining detail={detail} />
      {open && open in BLOCK_TITLES && <BlockDetail family={family} recipeId={recipeId} detail={detail} block={open} me={me} />}
      {chainsOf(recipe).map((c) => <Chain key={c.chain} {...props} chain={c} />)}
      <PickedLists family={family} recipeId={recipeId} />
      <Changes {...props} />
    </div>
  );
}

/** RecipePage shows one model recipe as chains of blocks with the live pointer, its changes and one-click roll back. */
export function RecipePage() {
  const { id = '', rid = '' } = useParams();
  const recipe = useRecipe(id, rid);
  const me = useMe();
  if (recipe.isError) return <ErrorState error={recipe.error} onRetry={() => void recipe.refetch()} />;
  if (!recipe.data) return <Skeleton label="Reading the recipe" />;
  return <RecipeView family={id} recipeId={rid} detail={recipe.data} me={me} />;
}
