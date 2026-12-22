import { useState } from 'react';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card } from '../../ui/Surfaces';
import { useRecipeList, useRecipeLists } from './recipeQueries';
import { shortDay } from './recipeWords';
import type { components } from '../../api/schema';

type ListRow = components['schemas']['RecipeListRow'];

function listWords(l: ListRow, noun: string): string {
  const practice = l.practice ? '. Practice: nothing was sent' : '';
  return `${count(l.treated)} ${noun} picked to act on, ${count(l.holdout)} held back to measure${practice}.`;
}

function MemberTable({ list, noun }: { list: ListRow; noun: string }) {
  if (list.membersHidden) return <p className="muted">{list.membersHidden}</p>;
  return (
    <div className="table-scroll">
      <table>
        <thead><tr><th scope="col">{noun}</th><th scope="col">Arm</th><th scope="col">Score</th></tr></thead>
        <tbody>
          {(list.members ?? []).map((m) => (
            <tr key={`${m.unit}-${m.arm}`}><td>{m.unit}</td><td>{m.arm === 'treated' ? 'picked' : 'held back'}</td><td>{m.score?.toFixed(2) ?? ''}</td></tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Members({ family, recipeId, date, noun }: { family: string; recipeId: string; date: string; noun: string }) {
  const one = useRecipeList(family, recipeId, date, true);
  if (one.isError) return <p role="alert">{one.error.message}</p>;
  if (!one.data) return <p>Reading the list…</p>;
  return <MemberTable list={one.data} noun={noun} />;
}

/** PickedLists shows a recipe's newest target list: its counts, and the picked units themselves on request. A list
 * whose unit names people shows its counts only. */
export function PickedLists({ family, recipeId }: { family: string; recipeId: string }) {
  const lists = useRecipeLists(family, recipeId);
  const [open, setOpen] = useState(false);
  const newest = lists.data?.lists[0];
  if (!newest) return null;
  const noun = newest.unitNoun ?? 'units';
  return (
    <Card label="Picked list" title={`Newest list, ${shortDay(newest.listDate)}`}>
      <p>{listWords(newest, noun)}</p>
      {open ? <Members family={family} recipeId={recipeId} date={newest.listDate} noun={noun} /> : <Button variant="text" onClick={() => setOpen(true)}>{`See the picked ${noun}`}</Button>}
    </Card>
  );
}
