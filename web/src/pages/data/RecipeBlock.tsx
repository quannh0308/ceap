import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Button } from '../../ui/Button';
import { Card } from '../../ui/Surfaces';
import { useProposeBlock, useRecipeUnits, useStartRecipeRun } from './recipeQueries';
import {
  BLOCK_TITLES, blockRole, CHAINS, blockSettings, blockFacts, blockVersions, isFinder, isSwappable, liveVersion, newestVersion, plainSentence,
  proposedVersion, settingsDiff, settingLabel, settingsWords, sourceWords, viewBlock,
  type BlockName, type BlockView, type RecipeDetail, type RecipeJson,
} from './recipeWords';

interface DetailProps {
  family: string;
  recipeId: string;
  detail: RecipeDetail;
  block: BlockName;
  me?: string[];
}

type Saved = ReturnType<typeof useProposeBlock>['data'];

function flowOf(block: BlockName): 'train' | 'score' | undefined {
  const chain = CHAINS.find((c) => (c.chain === 'train' || c.chain === 'score') && c.blocks.includes(block));
  return chain?.chain as 'train' | 'score' | undefined;
}

function SaveResult({ saved, waits }: { saved: Saved; waits: boolean }) {
  if (!saved) return null;
  if (!saved.saved) return <p role="alert">{saved.problems.map((p) => p.reason).join(' ')}</p>;
  return <p role="status">{`Saved as recipe version ${saved.version}.${waits ? ' It waits for Accept.' : ''}`}</p>;
}

function Versions({ family, recipeId, detail, block }: DetailProps) {
  const propose = useProposeBlock(family, recipeId);
  const versions = blockVersions(detail, block);
  const current = versions[versions.length - 1];
  return (
    <section aria-label="Block versions">
      <h3>Versions</h3>
      <ol className="recipe-moves">
        {[...versions].reverse().map((v) => (
          <li key={`${v.recipeVersion}-${v.blockVersion}`}>
            <span>{`Block version ${v.blockVersion}, from recipe version ${v.recipeVersion}, ${v.source}${v.live ? ', is live' : v.accepted ? ', was live' : ''}. ${v.sentence}`}</span>
            {v !== current && (
              <Button variant="text" disabled={propose.isPending}
                onClick={() => propose.mutate({ block, source: v.rawSource, settings: v.settings, acceptAfter: v.accepted })}>
                {`Roll back to block version ${v.blockVersion}`}
              </Button>
            )}
          </li>
        ))}
      </ol>
      {propose.isError && <p role="alert">{propose.error.message}</p>}
      <SaveResult saved={propose.data} waits={false} />
    </section>
  );
}

function Diff({ detail, block }: { detail: RecipeDetail; block: BlockName }) {
  const next = proposedVersion(detail);
  if (!next || !detail.live) return null;
  const now = blockSettings(liveVersion(detail), block);
  const then = blockSettings(next, block);
  const lines = settingsDiff(now.settings, then.settings);
  return (
    <section aria-label="Live against proposed">
      <h3>{`Live against proposed version ${next.version}`}</h3>
      {lines.length === 0 ? <p className="muted">The proposed version does not change this block.</p> : (
        <>
          <p>{`Now: ${now.sentence}`}</p>
          <p>{`Proposed: ${then.sentence}`}</p>
          <ul className="recipe-diff">{lines.map((l) => <li key={l}>{l}</li>)}</ul>
        </>
      )}
    </section>
  );
}

function parseSettings(text: string): Record<string, unknown> | undefined {
  try {
    return JSON.parse(text) as Record<string, unknown>;
  } catch {
    return undefined;
  }
}

type Scalar = string | number | boolean;

function isScalar(v: unknown): v is Scalar {
  return typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean';
}

function Field({ name, value, onChange }: { name: string; value: Scalar; onChange: (v: Scalar) => void }) {
  const label = settingLabel(name);
  if (typeof value === 'boolean') {
    return <label className="recipe-field recipe-field-check"><input type="checkbox" checked={value} onChange={(e) => onChange(e.target.checked)} /> {label}</label>;
  }
  if (typeof value === 'number') {
    return <label className="recipe-field">{label}<input type="number" value={value} onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))} /></label>;
  }
  return <label className="recipe-field">{label}<input type="text" value={value} onChange={(e) => onChange(e.target.value)} /></label>;
}

function Change({ family, recipeId, block, settings }: { family: string; recipeId: string; block: BlockName; settings?: Record<string, unknown> }) {
  const [form, setForm] = useState<Record<string, unknown>>(settings ?? {});
  const [text, setText] = useState(JSON.stringify(settings ?? {}, null, 2));
  const [bad, setBad] = useState(false);
  const propose = useProposeBlock(family, recipeId);
  const fields = Object.entries(form).filter(([, v]) => isScalar(v)).sort(([a], [b]) => a.localeCompare(b)) as [string, Scalar][];
  const saveForm = () => {
    setBad(false);
    propose.mutate({ block, source: 'prompt', settings: form });
  };
  const saveJson = () => {
    const parsed = parseSettings(text);
    setBad(!parsed);
    if (parsed) propose.mutate({ block, source: 'prompt', settings: parsed });
  };
  return (
    <section aria-label="Change this block">
      <h3>Change this block</h3>
      {fields.length > 0 ? (
        <div className="recipe-form">
          {fields.map(([k, v]) => <Field key={k} name={k} value={v} onChange={(x) => setForm({ ...form, [k]: x })} />)}
          <Button variant="tonal" onClick={saveForm} disabled={propose.isPending}>Propose this change</Button>
        </div>
      ) : <p className="muted">This block has no simple setting to change here. An engineer can change it below.</p>}
      <details className="recipe-engineer">
        <summary>Engineer: change every setting as JSON</summary>
        <label className="recipe-settings">Settings<textarea value={text} rows={6} onChange={(e) => setText(e.target.value)} /></label>
        <Button variant="text" onClick={saveJson} disabled={propose.isPending}>Propose the JSON</Button>
      </details>
      {bad && <p role="alert">These settings are not valid. Check the brackets and quotes.</p>}
      {propose.isError && <p role="alert">{propose.error.message}</p>}
      <SaveResult saved={propose.data} waits />
    </section>
  );
}

function RunBlock({ family, recipeId, detail, block }: DetailProps) {
  const start = useStartRecipeRun(family, recipeId);
  const flow = flowOf(block);
  if (!flow || (flow === 'score' && !detail.live) || isFinder(detail.recipe as RecipeJson)) return null;
  return (
    <p className="recipe-actions">
      <Button variant="text" onClick={() => start.mutate({ flow, mode: 'single', block, recipeVersion: newestVersion(detail) })} disabled={start.isPending}>Run this block</Button>
      {start.isError && <span role="alert">{start.error.message}</span>}
      {start.isSuccess && <span role="status">Started this block alone, on the earlier blocks' newest outputs.</span>}
    </p>
  );
}

function SettingsList({ settings }: { settings?: Record<string, unknown> }) {
  const words = settingsWords(settings);
  return words.length > 0 ? <ul className="recipe-diff" aria-label="Settings">{words.map((w) => <li key={w}>{w}</li>)}</ul> : null;
}

/** LastRun says what the block did in its newest run, with its cost and counts, as the chain's card does. */
function lastView(detail: RecipeDetail, block: BlockName) {
  const chain = CHAINS.find((c) => c.chain !== 'events' && c.blocks.includes(block));
  return chain ? viewBlock(detail.runs, chain.flow, block, chain.blocks) : undefined;
}

function lastTitle(view: BlockView): string {
  const verdicts: Record<string, string> = { lost: ', worse than the baseline', beat: ', beat the baseline' };
  const lost = verdicts[view.block?.verdict ?? ''] ?? '';
  return `Last run: ${view.state}${lost}${view.run?.mode === 'practice' ? ', practice' : ''}`;
}

function lastSaid(view: BlockView): string {
  return view.reason || view.block?.sentence || 'It ran but wrote no result.';
}

function LastRun({ detail, block, me = [] }: { detail: RecipeDetail; block: BlockName; me?: string[] }) {
  const view = lastView(detail, block);
  if (!view?.run) return <p className="muted">This block has not run yet.</p>;
  return (
    <section aria-label="Last run">
      <h3>{lastTitle(view)}</h3>
      <p>{plainSentence(lastSaid(view), me)}</p>
      <p className="block-facts">{blockFacts(view.block)}</p>
    </section>
  );
}

/** BlockIntro says what the block does, what filled it and its last sentence. */
function BlockIntro({ family, recipeId, recipe, detail, block }: { family: string; recipeId: string; recipe: RecipeJson; detail: DetailProps['detail']; block: DetailProps['block'] }) {
  const b = recipe.blocks?.[block];
  const units = useRecipeUnits(family, recipeId, recipe.unit?.kind);
  return (
    <>
      <p>{`${blockRole(block, recipe.unit?.kind, units)} Filled by ${sourceWords(b?.source)}.`}</p>
      <p>{detail.words.find((w) => w.block === block)?.sentence}</p>
    </>
  );
}

/** BlockDetail opens one block: its settings in words, its versions with roll back, the diff of live against proposed. */
export function BlockDetail({ family, recipeId, detail, block, me }: DetailProps) {
  const recipe = detail.recipe as RecipeJson;
  const b = recipe.blocks?.[block];
  return (
    <Card title={`${BLOCK_TITLES[block]} block`} label="Block detail" actions={<Link to={`/data/${family}/recipes/${recipeId}`}>Close</Link>}>
      <BlockIntro family={family} recipeId={recipeId} recipe={recipe} detail={detail} block={block} />
      <SettingsList settings={b?.settings} />
      <LastRun detail={detail} block={block} me={me} />
      <RunBlock family={family} recipeId={recipeId} detail={detail} block={block} />
      <Diff detail={detail} block={block} />
      <Versions family={family} recipeId={recipeId} detail={detail} block={block} />
      {isSwappable(recipe.purpose, block) && <Change key={JSON.stringify(b?.settings)} family={family} recipeId={recipeId} block={block} settings={b?.settings} />}
    </Card>
  );
}
