import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Button } from '../../ui/Button';
import { Card } from '../../ui/Surfaces';
import { useProposeBlock, useStartRecipeRun } from './recipeQueries';
import {
  BLOCK_ROLES, BLOCK_TITLES, CHAINS, blockSettings, blockVersions, isSwappable, liveVersion, newestVersion, proposedVersion, settingsDiff,
  settingsWords, sourceWords,
  type BlockName, type RecipeDetail, type RecipeJson,
} from './recipeWords';

interface DetailProps {
  family: string;
  recipeId: string;
  detail: RecipeDetail;
  block: BlockName;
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
            <span>{`Block version ${v.blockVersion}, from recipe version ${v.recipeVersion}, ${v.source}${v.accepted ? ', was live' : ''}. ${v.sentence}`}</span>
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

function Change({ family, recipeId, block, settings }: { family: string; recipeId: string; block: BlockName; settings?: Record<string, unknown> }) {
  const [text, setText] = useState(JSON.stringify(settings ?? {}, null, 2));
  const [bad, setBad] = useState(false);
  const propose = useProposeBlock(family, recipeId);
  const save = () => {
    const parsed = parseSettings(text);
    setBad(!parsed);
    if (parsed) propose.mutate({ block, source: 'prompt', settings: parsed });
  };
  return (
    <section aria-label="Change this block">
      <h3>Change this block</h3>
      <label className="recipe-settings">Settings<textarea value={text} rows={6} onChange={(e) => setText(e.target.value)} /></label>
      <Button variant="tonal" onClick={save} disabled={propose.isPending}>Propose this change</Button>
      {bad && <p role="alert">These settings are not valid. Check the brackets and quotes.</p>}
      {propose.isError && <p role="alert">{propose.error.message}</p>}
      <SaveResult saved={propose.data} waits />
    </section>
  );
}

function RunBlock({ family, recipeId, detail, block }: DetailProps) {
  const start = useStartRecipeRun(family, recipeId);
  const flow = flowOf(block);
  if (!flow || (flow === 'score' && !detail.live)) return null;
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

/** BlockDetail opens one block: its settings in words, its versions with roll back, the diff of live against proposed. */
export function BlockDetail({ family, recipeId, detail, block }: DetailProps) {
  const recipe = detail.recipe as RecipeJson;
  const b = recipe.blocks?.[block];
  return (
    <Card title={`${BLOCK_TITLES[block]} block`} label="Block detail" actions={<Link to={`/data/${family}/recipes/${recipeId}`}>Close</Link>}>
      <p>{`${BLOCK_ROLES[block]} Filled by ${sourceWords(b?.source)}.`}</p>
      <p>{detail.words.find((w) => w.block === block)?.sentence}</p>
      <SettingsList settings={b?.settings} />
      <RunBlock family={family} recipeId={recipeId} detail={detail} block={block} />
      <Diff detail={detail} block={block} />
      <Versions family={family} recipeId={recipeId} detail={detail} block={block} />
      {isSwappable(recipe.purpose, block) && <Change key={JSON.stringify(b?.settings)} family={family} recipeId={recipeId} block={block} settings={b?.settings} />}
    </Card>
  );
}
