import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card, ErrorState, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useApproveProposal, useCreateRecipe, useHideRecipe, useRecipes } from './recipeQueries';
import { PURPOSE_WORDS, modelWords, unitWords, type RecipeSummary } from './recipeWords';
import '../../styles/recipes.css';

/** liveWords is the state line CEAP words by one rule for the list, the recipe page and the page check. */
function liveWords(r: RecipeSummary): string {
  if (r.state) return r.state;
  return r.live ? `Live: version ${r.live.recipeVersion}, ${modelWords(r.live.modelVersion)}` : 'Not live yet';
}

/** metricWords says a live model error such as "WAPE 17.5% on rides, days 1-7" as "Off by 17.5% on rides, days 1 to 7". */
export function metricWords(metric: string): string {
  return metric.replace(/^WAPE\s+([\d.]+%)/, 'Off by $1').replace(/\bdays (\d+)-(\d+)\b/, 'days $1 to $2');
}

const PROMPT_EXAMPLE = 'For example: each Monday, pick the 10 busiest zone-hours of the coming week and send them to my route, keeping some back to measure.';

/** PromptBox makes a recipe from the owner's words; CEAP saves it as a draft that waits for Accept. */
export function PromptBox({ family, first }: { family: string; first: boolean }) {
  const [text, setText] = useState('');
  const create = useCreateRecipe(family);
  const navigate = useNavigate();
  const saved = create.data;
  const submit = () => create.mutate(text.trim(), { onSuccess: (s) => { if (s.saved && s.recipeId) navigate(`/data/${family}/recipes/${s.recipeId}`); } });
  return (
    <Card title={first ? 'No recipe yet: describe one in words' : 'Describe a new recipe in words'} label="Describe a recipe">
      <p className="muted">Say what CEAP should learn, what it should pick and where the list goes. CEAP fills the blocks from your data and saves a draft. Nothing runs or is sent until you accept it.</p>
      <label className="recipe-settings">What should this recipe do?
        <textarea value={text} rows={3} placeholder={PROMPT_EXAMPLE} onChange={(e) => setText(e.target.value)} />
      </label>
      <p className="recipe-actions">
        <Button variant="tonal" onClick={submit} disabled={create.isPending || text.trim().length < 10}>{create.isPending ? 'Making the recipe…' : 'Make the recipe'}</Button>
      </p>
      {create.isError && <p role="alert">{create.error.message}</p>}
      {saved && !saved.saved && <p role="alert">{`CEAP could not make this recipe: ${saved.problems.map((p) => p.reason).join(' ')}`}</p>}
    </Card>
  );
}

const FINDS: Record<string, string> = { anomaly: 'unusual days', changes: 'what changed' };

/** modelFact says the live model's measured result: an error for a forecast, a ranking score for the others. */
export function modelFact(r: RecipeSummary): { label: string; words: string } {
  if (!r.championMetric) return { label: r.purpose === 'forecast' ? 'Live model error' : 'Live model', words: 'not measured yet' };
  const auc = /^AUC ([\d.]+)/.exec(r.championMetric);
  if (auc) return { label: 'Live model', words: `ranks ${Math.round(Number(auc[1]) * 100)} of 100 pairs the right way round (AUC ${Number(auc[1]).toFixed(2)})` };
  return { label: ERROR_MEASURE.test(r.championMetric) ? 'Live model error' : 'Live model', words: metricWords(r.championMetric) };
}

/** ERROR_MEASURE is a measure where lower is better, the only kind a page may label an error. */
const ERROR_MEASURE = /^(WAPE|MAE|RMSE|uses last week)/i;

function HideButton({ family, r }: { family: string; r: RecipeSummary }) {
  const hide = useHideRecipe(family);
  const hidden = !!r.hidden;
  return (
    <span className="recipe-actions">
      <Button variant="text" onClick={() => hide.mutate({ rid: r.recipeId, hidden: !hidden })} disabled={hide.isPending}>{hidden ? 'Show it again' : 'Hide'}</Button>
      {hide.isError && <span role="alert">{hide.error.message}</span>}
    </span>
  );
}

function RowNotes({ family, r, titles }: { family: string; r: RecipeSummary; titles: Record<string, string> }) {
  return (
    <>
      {r.duplicateOf && (
        <p className="muted">Same title and purpose as <Link to={`/data/${family}/recipes/${r.duplicateOf}`}>{titles[r.duplicateOf] ?? 'another recipe'}</Link>, which CEAP keeps listed. Hide that one to list this one instead.</p>
      )}
      {r.hiddenWhy && !r.duplicateOf && <p className="muted">{`Hidden: ${r.hiddenWhy}`}</p>}
      {(r.checks ?? []).map((c) => <p key={c} className="recipe-check">{`CEAP's check: ${c}`}</p>)}
    </>
  );
}

function PickFacts({ r }: { r: RecipeSummary }) {
  const finds = FINDS[r.purpose];
  if (finds) return <div><dt>Finds</dt><dd>{finds}</dd></div>;
  const model = modelFact(r);
  return (
    <>
      {r.unit === 'dataset' ? <div><dt>Reads</dt><dd>every row</dd></div> : <div><dt>Picks</dt><dd>{unitWords(r.unit) || 'not known yet'}</dd></div>}
      <div><dt>{model.label}</dt><dd>{model.words}</dd></div>
      <div><dt>Last list</dt><dd>{r.lastListSize === undefined ? 'no list yet' : count(r.lastListSize)}</dd></div>
    </>
  );
}

function RecipeRow({ family, r, titles }: { family: string; r: RecipeSummary; titles: Record<string, string> }) {
  return (
    <li className="recipe-row">
      <Link to={`/data/${family}/recipes/${r.recipeId}`} className="recipe-row-title">{r.title}</Link>
      <RowNotes family={family} r={r} titles={titles} />
      <dl className="recipe-row-facts">
        <div><dt>Purpose</dt><dd>{PURPOSE_WORDS[r.purpose] ?? r.purpose}</dd></div>
        <PickFacts r={r} />
        <div><dt>State</dt><dd>{liveWords(r)}</dd></div>
      </dl>
      {!r.test && !r.duplicateOf && <HideButton family={family} r={r} />}
    </li>
  );
}

function ApproveButton({ family, r }: { family: string; r: RecipeSummary }) {
  const approve = useApproveProposal(family);
  return (
    <span className="recipe-actions">
      <Button variant="tonal" onClick={() => approve.mutate({ rid: r.recipeId, purpose: r.purpose })} disabled={approve.isPending}>{approve.isPending ? 'Approving…' : 'Approve'}</Button>
      {approve.isError && <span role="alert">{approve.error.message}</span>}
    </span>
  );
}

/** ProposedList lists the recipes CEAP proposed from its own reading of the data, each with its approve action. */
function ProposedList({ family, recipes, titles }: { family: string; recipes: RecipeSummary[]; titles: Record<string, string> }) {
  return (
    <Card title={`Proposed by CEAP (${recipes.length})`} label="Proposed recipes">
      <p className="muted">CEAP read your data and proposed these recipes. None of them runs or sends anything until you approve it. Approving one makes it live and starts its first run; you can hide the ones you do not want.</p>
      <ul className="recipe-list">
        {recipes.map((r) => (
          <li key={r.recipeId} className="recipe-row">
            <Link to={`/data/${family}/recipes/${r.recipeId}`} className="recipe-row-title">{r.title}</Link>
            {r.proposedWhy && <p className="muted">{r.proposedWhy}</p>}
            <RowNotes family={family} r={r} titles={titles} />
            <dl className="recipe-row-facts">
              <div><dt>Purpose</dt><dd>{PURPOSE_WORDS[r.purpose] ?? r.purpose}</dd></div>
              <PickFacts r={r} />
            </dl>
            <ApproveButton family={family} r={r} />
            <HideButton family={family} r={r} />
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** Recipes lists the family's model recipes with their purpose, unit, live model result and last target list size;
 * hidden and test recipes fold away, and nothing is deleted. */
function RecipeList({ family, recipes }: { family: string; recipes: RecipeSummary[] }) {
  const titles = Object.fromEntries(recipes.map((r) => [r.recipeId, r.title]));
  const proposed = recipes.filter((r) => !r.test && !r.hidden && r.proposed);
  const real = recipes.filter((r) => !r.test && !r.hidden && !r.proposed);
  const hidden = recipes.filter((r) => !r.test && r.hidden);
  const tests = recipes.filter((r) => r.test);
  const row = (r: RecipeSummary) => <RecipeRow key={r.recipeId} family={family} r={r} titles={titles} />;
  return (
    <>
      {proposed.length > 0 && <ProposedList family={family} recipes={proposed} titles={titles} />}
      {real.length > 0 && (
        <Card label="Recipes">
          <ul className="recipe-list">{real.map(row)}</ul>
        </Card>
      )}
      <PromptBox family={family} first={real.length === 0 && proposed.length === 0} />
      {hidden.length > 0 && (
        <Fold title={`Hidden recipes (${hidden.length})`}>
          <p className="muted">Recipes you hid, recipes that repeat the title and purpose of a listed one, and recipes whose outcome needs data this family does not have. Nothing is deleted; show one again to list it above.</p>
          <ul className="recipe-list">{hidden.map(row)}</ul>
        </Fold>
      )}
      {tests.length > 0 && (
        <Fold title={`Test recipes (${tests.length})`}>
          <p className="muted">Recipes a build or a check made to test CEAP. They are kept for the record; you can leave them alone.</p>
          <ul className="recipe-list">{tests.map(row)}</ul>
        </Fold>
      )}
    </>
  );
}

export function Recipes() {
  const { id = '' } = useParams();
  const recipes = useRecipes(id);
  let body = <Skeleton label="Reading the recipes" />;
  if (recipes.isError) body = <ErrorState error={recipes.error} onRetry={() => void recipes.refetch()} />;
  else if (recipes.data) body = <RecipeList family={id} recipes={recipes.data.recipes} />;
  return (
    <div className="recipe-page">
      <PageHeader title="Model recipes" subtitle="Each recipe learns from your data and picks targets, as chains of blocks you can see and change." />
      {body}
    </div>
  );
}
