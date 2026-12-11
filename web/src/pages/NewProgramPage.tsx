import { GoalHelp, GoalSentence } from '../components/GoalHelp';
import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import type { ApiClient } from '../api/client';
import { readData } from '../api/result';
import { ProgramEditor } from '../components/ProgramEditor';
import type { ParseProblem } from '../lib/programYaml';
import { listInstalledTemplates } from '../lib/apps';
import { useApps } from './AppsPage';

class ProblemsError extends Error {
  constructor(readonly problems: ParseProblem[]) {
    super('the program has problems');
  }
}

async function saveProgram(api: ApiClient, specYaml: string, gapsSql: string) {
  const result = await api.POST('/programs', { body: { specYaml, gapsSql } });
  if (result.data) return result.data;
  const details = (result.error as { details?: ParseProblem[]; message?: string } | undefined)?.details ?? [];
  const problems = details.filter((d) => d.path !== undefined);
  if (problems.length > 0) throw new ProblemsError(problems);
  throw new Error((result.error as { message?: string } | undefined)?.message ?? `save failed with ${result.response.status}`);
}

function TemplateHint({ templates }: { templates: string[] }) {
  if (templates.length > 0) return <p className="hint">Templates come from installed apps. <Link to="/apps">Find more in the App Store.</Link></p>;
  return <p className="hint">No installed app offers a template yet. <Link to="/apps">Install one in the App Store</Link>, or describe your goal.</p>;
}

function DraftForm({ onDraft }: { onDraft: (body: { datasetId: string; template?: string; goal?: string }) => void }) {
  const apps = useApps();
  const templates = listInstalledTemplates(apps.data?.items ?? []);
  const [datasetId, setDatasetId] = useState('');
  const [template, setTemplate] = useState('');
  const [goal, setGoal] = useState('');
  return (
    <form onSubmit={(e) => { e.preventDefault(); onDraft(template ? { datasetId, template } : { datasetId, goal }); }}>
      <label>Dataset id <input value={datasetId} onChange={(e) => setDatasetId(e.target.value)} required /></label>
      <label>
        Template
        <select value={template} onChange={(e) => setTemplate(e.target.value)}>
          <option value="">none, use my goal</option>
          {templates.map((t) => <option key={t} value={t}>{t}</option>)}
        </select>
      </label>
      <TemplateHint templates={templates} />
      <label>Goal <input value={goal} maxLength={500} disabled={template !== ''} onChange={(e) => setGoal(e.target.value)} /></label>
      <button type="submit">Draft the program</button>
    </form>
  );
}

function SaveResult({ error, saved }: { error: Error | null; saved?: { id: string; version: number } }) {
  if (error && !(error instanceof ProblemsError)) return <p role="alert">{error.message}</p>;
  if (!saved) return null;
  return (
    <p role="status">
      Saved {saved.id} version {saved.version}. <Link to={`/programs/${saved.id}/preview`}>Preview it</Link>
    </p>
  );
}

export function NewProgramPage() {
  const api = useApi();
  const [specYaml, setSpecYaml] = useState('');
  const draft = useMutation({
    mutationFn: async (body: { datasetId: string; template?: string; goal?: string }) => readData(await api.POST('/programs/draft', { body })),
    onSuccess: (d) => setSpecYaml(d.specYaml),
  });
  const save = useMutation({ mutationFn: () => saveProgram(api, specYaml, draft.data?.gapsSql ?? '') });
  const problems = save.error instanceof ProblemsError ? save.error.problems : [...(draft.data?.problems ?? [])];
  return (
    <section>
      <h1>Stage 4: Set a goal</h1>
      <GoalHelp />
      <DraftForm onDraft={(body) => draft.mutate(body)} />
      {draft.isError && <p role="alert">{draft.error.message}</p>}
      {draft.data && (
        <>
          <GoalSentence specYaml={specYaml} />
          <ProgramEditor key={draft.data.specYaml} initialYaml={draft.data.specYaml} problems={problems} onChange={setSpecYaml} />
          <details><summary>gaps.sql (read only)</summary><pre>{draft.data.gapsSql}</pre></details>
          <button onClick={() => save.mutate()} disabled={save.isPending}>Save the program</button>
        </>
      )}
      <SaveResult error={save.error} saved={save.data} />
    </section>
  );
}
