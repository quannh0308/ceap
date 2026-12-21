import { Link, useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useRecipes } from './recipeQueries';
import { PURPOSE_WORDS, modelWords, unitWords, type RecipeSummary } from './recipeWords';
import '../../styles/recipes.css';

function liveWords(r: RecipeSummary): string {
  return r.live ? `Live: version ${r.live.recipeVersion}, ${modelWords(r.live.modelVersion)}` : 'Not live yet';
}

function RecipeRow({ family, r }: { family: string; r: RecipeSummary }) {
  return (
    <li className="recipe-row">
      <Link to={`/data/${family}/recipes/${r.recipeId}`} className="recipe-row-title">{r.title}</Link>
      <dl className="recipe-row-facts">
        <div><dt>Purpose</dt><dd>{PURPOSE_WORDS[r.purpose] ?? r.purpose}</dd></div>
        <div><dt>Picks</dt><dd>{unitWords(r.unit) || 'not known yet'}</dd></div>
        <div><dt>Live model error</dt><dd>{r.championMetric ?? 'not measured yet'}</dd></div>
        <div><dt>Last list</dt><dd>{r.lastListSize === undefined ? 'no list yet' : count(r.lastListSize)}</dd></div>
        <div><dt>State</dt><dd>{liveWords(r)}</dd></div>
      </dl>
    </li>
  );
}

/** Recipes lists the family's model recipes with their purpose, unit, live model error and last target list size. */
function RecipeList({ family, recipes }: { family: string; recipes: RecipeSummary[] }) {
  if (recipes.length === 0) return <EmptyState title="No recipe yet" text="A recipe is made when you accept a model or describe one in words." />;
  return (
    <Card label="Recipes">
      <ul className="recipe-list">{recipes.map((r) => <RecipeRow key={r.recipeId} family={family} r={r} />)}</ul>
    </Card>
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
