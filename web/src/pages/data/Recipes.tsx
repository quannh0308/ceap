import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card, ErrorState, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useCreateRecipe, useRecipes } from './recipeQueries';
import { PURPOSE_WORDS, modelWords, unitWords, type RecipeSummary } from './recipeWords';
import '../../styles/recipes.css';

function liveWords(r: RecipeSummary): string {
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

function RecipeRow({ family, r }: { family: string; r: RecipeSummary }) {
  return (
    <li className="recipe-row">
      <Link to={`/data/${family}/recipes/${r.recipeId}`} className="recipe-row-title">{r.title}</Link>
      <dl className="recipe-row-facts">
        <div><dt>Purpose</dt><dd>{PURPOSE_WORDS[r.purpose] ?? r.purpose}</dd></div>
        <div><dt>Picks</dt><dd>{unitWords(r.unit) || 'not known yet'}</dd></div>
        <div><dt>Live model error</dt><dd>{r.championMetric ? metricWords(r.championMetric) : 'not measured yet'}</dd></div>
        <div><dt>Last list</dt><dd>{r.lastListSize === undefined ? 'no list yet' : count(r.lastListSize)}</dd></div>
        <div><dt>State</dt><dd>{liveWords(r)}</dd></div>
      </dl>
    </li>
  );
}

/** Recipes lists the family's model recipes with their purpose, unit, live model error and last target list size. */
function RecipeList({ family, recipes }: { family: string; recipes: RecipeSummary[] }) {
  const real = recipes.filter((r) => !r.test);
  const tests = recipes.filter((r) => r.test);
  return (
    <>
      {real.length > 0 && (
        <Card label="Recipes">
          <ul className="recipe-list">{real.map((r) => <RecipeRow key={r.recipeId} family={family} r={r} />)}</ul>
        </Card>
      )}
      <PromptBox family={family} first={real.length === 0} />
      {tests.length > 0 && (
        <Fold title={`Test recipes (${tests.length})`}>
          <p className="muted">Recipes a build or a check made to test CEAP. They are kept for the record; you can leave them alone.</p>
          <ul className="recipe-list">{tests.map((r) => <RecipeRow key={r.recipeId} family={family} r={r} />)}</ul>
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
