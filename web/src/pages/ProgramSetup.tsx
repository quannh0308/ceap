import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readSpec, type Program } from '../api/queries';
import { readData } from '../api/result';
import { readActionKinds } from '../lib/goal';
import { isProblems, programToYaml, readBudget, writeBudget, yamlToProgram, type ProgramForm } from '../lib/programYaml';
import { count, percent } from '../lib/format';
import { label, readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Card, ErrorState } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { ConnectActions } from './ConnectActions';
import { ProgramApps } from './ProgramApps';
import { HandOffCard } from './HandOffCard';
import { ScheduleCard } from './ScheduleCard';

export function applyLimits(form: ProgramForm, holdout: string, budgets: Record<string, string>): ProgramForm {
  let next: ProgramForm = holdout === '' ? form : { ...form, holdout: Number(holdout) / 100 };
  for (const [name, value] of Object.entries(budgets)) next = writeBudget(next, name, Number(value));
  return next;
}

function DataSection({ program }: { program: Program }) {
  const spec = readSpec(program.specYaml);
  const excluded = spec.eligibility?.exclude ?? [];
  return (
    <Card title="Data and what counts as missing">
      <dl className="facts">
        <div><dt>Data</dt><dd><Link to={`/data/${program.datasetId}`}>{readableName(program.datasetId)}</Link></dd></div>
        <div><dt>One record is one</dt><dd>{(spec.subject ?? '').replace(/_/g, ' ')}</dd></div>
        <div><dt>Left out</dt><dd>{excluded.length > 0 ? excluded.map((e) => label(`exclude:${e}`)).join(', ') : 'Nothing'}</dd></div>
        <div><dt>Ask again after</dt><dd>{spec.eligibility?.cooldown_days ? `${spec.eligibility.cooldown_days} days` : 'No wait'}</dd></div>
      </dl>
    </Card>
  );
}

function LimitsForm({ program, form, onDone }: { program: Program; form: ProgramForm; onDone: () => void }) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  const [holdout, setHoldout] = useState(String(Math.round(Number(form.holdout ?? 0.1) * 100)));
  const [budgets, setBudgets] = useState<Record<string, string>>(Object.fromEntries(Object.entries(readBudget(form)).map(([k, v]) => [k, String(v)])));
  const save = useMutation({
    mutationFn: async () => readData(await api.POST('/programs', { body: { specYaml: programToYaml(applyLimits(form, holdout, budgets)), gapsSql: program.gapsSql } })),
    onSuccess: (saved) => { snack(`Saved as version ${saved.version}.`); void client.invalidateQueries({ queryKey: ['program', program.id] }); onDone(); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Edit budgets and control group">
      <label className="field">Control group, percent of records left alone (5 to 50)<input type="number" min={5} max={50} value={holdout} onChange={(e) => setHoldout(e.target.value)} /></label>
      {Object.keys(budgets).map((key) => (
        <label key={key} className="field">{label(key)}<input type="number" min={0} value={budgets[key]} onChange={(e) => setBudgets({ ...budgets, [key]: e.target.value })} /></label>
      ))}
      {save.isError && <ErrorState error={save.error} />}
      <div className="toolbar"><Button type="submit" disabled={save.isPending}>Save</Button><Button variant="text" onClick={onDone}>Cancel</Button></div>
    </form>
  );
}

function LimitsSection({ program }: { program: Program }) {
  const [editing, setEditing] = useState(false);
  const parsed = yamlToProgram(program.specYaml);
  if (isProblems(parsed)) return null;
  const budgets = Object.entries(readBudget(parsed));
  const edit = editing ? null : <Button variant="outlined" onClick={() => setEditing(true)}>Edit limits</Button>;
  return (
    <Card title="Budgets and control group" actions={edit}>
      {editing ? <LimitsForm program={program} form={parsed} onDone={() => setEditing(false)} /> : (
        <dl className="facts">
          <div><dt>Control group</dt><dd>{percent(Number(parsed.holdout ?? 0))} of records left alone to measure the effect</dd></div>
          {budgets.map(([key, value]) => <div key={key}><dt>{label(key)}</dt><dd>{count(value)}</dd></div>)}
        </dl>
      )}
      <p className="muted">Saving makes a new version of the program. Runs already done keep their version.</p>
    </Card>
  );
}

export function ProgramSetup({ program }: { program: Program }) {
  const kinds = readActionKinds(readSpec(program.specYaml));
  return (
    <>
      <DataSection program={program} />
      <h2 className="section-title">Actions it may take</h2>
      <ConnectActions id={program.id} kinds={kinds} />
      <HandOffCard program={program} />
      <ProgramApps id={program.id} />
      <ScheduleCard program={program} />
      <LimitsSection program={program} />
      <Card title="The program files">
        <p className="muted">Version {program.version}. Most people never need these.</p>
        <details><summary>Show the files</summary><pre>{program.specYaml}</pre><pre>{program.gapsSql}</pre></details>
      </Card>
    </>
  );
}
