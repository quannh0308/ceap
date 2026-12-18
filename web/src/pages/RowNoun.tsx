import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { Button } from '../ui/Button';
import { useSnackbar } from '../ui/Snackbar';
import { Card, describeProblem } from '../ui/Surfaces';
import { useDataHome } from './data/homeQueries';

function useSaveNoun(family: string, table: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (noun: string) => readData(await api.PUT('/families/{id}/nouns', { params: { path: { id: family } }, body: { dataset: table, noun } })),
    onSuccess: () => Promise.all(['data-home', 'data-actions'].map((key) => client.invalidateQueries({ queryKey: [key, family] }))),
  });
}

export function RowNoun({ table }: { table: string }) {
  const { id = '' } = useParams();
  const noun = useDataHome(id).data?.contains.find((c) => c.dataset === table)?.noun;
  const [text, setText] = useState<string | undefined>(undefined);
  const save = useSaveNoun(id, table);
  const notify = useSnackbar();
  if (!noun) return null;
  if (text === undefined) {
    return <Card title="What one row is"><p>One row is one <strong>{noun}</strong>. <Button variant="text" icon="edit" onClick={() => setText(noun)}>Edit</Button></p></Card>;
  }
  const submit = () => save.mutate(text, {
    onSuccess: () => { setText(undefined); notify(`One row of ${table} is now called a ${text.trim().toLowerCase()}.`); },
    onError: (e) => notify(`Could not save: ${describeProblem(e)}`),
  });
  return (
    <Card title="What one row is"><form className="chip-row" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <label className="field">One row is one<input value={text} maxLength={40} onChange={(e) => setText(e.target.value)} /></label>
      <Button variant="filled" icon="check" type="submit" disabled={save.isPending || text.trim() === ''}>Save</Button>
      <Button variant="text" onClick={() => setText(undefined)}>Cancel</Button>
    </form></Card>
  );
}
