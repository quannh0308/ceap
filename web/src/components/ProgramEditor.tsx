import { useState } from 'react';
import type { ParseProblem, ProgramForm } from '../lib/programYaml';
import { isProblems, programToYaml, readBudget, writeBudget, yamlToProgram } from '../lib/programYaml';

interface ProgramEditorProps {
  initialYaml: string;
  problems: ParseProblem[];
  onChange: (yaml: string) => void;
}

function FieldProblems({ path, problems }: { path: string; problems: ParseProblem[] }) {
  const mine = problems.filter((p) => p.path === path || p.path.startsWith(`${path}.`));
  return mine.length === 0 ? null : <span role="alert">{mine.map((p) => p.message).join('; ')}</span>;
}

const FIELD_PATHS = ['program', 'dataset', 'subject', 'holdout', 'arbitration', 'yaml'];

function OtherProblems({ problems }: { problems: ParseProblem[] }) {
  const other = problems.filter((p) => !FIELD_PATHS.some((f) => p.path === f || p.path.startsWith(`${f}.`)));
  return other.length === 0 ? null : (
    <ul aria-label="Other problems">
      {other.map((p) => (
        <li key={p.path + p.message}>
          {p.path}: {p.message}
        </li>
      ))}
    </ul>
  );
}

function TextField({ label, path, value, problems, onChange }: { label: string; path: string; value: string; problems: ParseProblem[]; onChange: (v: string) => void }) {
  return (
    <label>
      {label} <input value={value} onChange={(e) => onChange(e.target.value)} />
      <FieldProblems path={path} problems={problems} />
    </label>
  );
}

function BudgetFields({ form, problems, onChange }: { form: ProgramForm; problems: ParseProblem[]; onChange: (f: ProgramForm) => void }) {
  return (
    <fieldset>
      <legend>Budgets</legend>
      {Object.entries(readBudget(form)).map(([name, value]) => (
        <label key={name}>
          {name} <input type="number" value={value} onChange={(e) => onChange(writeBudget(form, name, Number(e.target.value)))} />
        </label>
      ))}
      <FieldProblems path="arbitration" problems={problems} />
    </fieldset>
  );
}

function useProgramEditor(initialYaml: string, onChange: (yaml: string) => void) {
  const parsed = yamlToProgram(initialYaml);
  const [form, setForm] = useState<ProgramForm>(isProblems(parsed) ? { program: '', dataset: '' } : parsed);
  const [text, setText] = useState(initialYaml);
  const [parseProblems, setParseProblems] = useState<ParseProblem[]>(isProblems(parsed) ? parsed : []);
  const updateForm = (next: ProgramForm) => {
    setForm(next);
    const yaml = programToYaml(next);
    setText(yaml);
    setParseProblems([]);
    onChange(yaml);
  };
  const updateText = (yaml: string) => {
    setText(yaml);
    onChange(yaml);
    const next = yamlToProgram(yaml);
    setParseProblems(isProblems(next) ? next : []);
    if (!isProblems(next)) setForm(next);
  };
  return { form, text, parseProblems, updateForm, updateText };
}

export function ProgramEditor({ initialYaml, problems, onChange }: ProgramEditorProps) {
  const { form, text, parseProblems, updateForm, updateText } = useProgramEditor(initialYaml, onChange);
  const all = [...problems, ...parseProblems];
  const field = (key: string) => (v: string) => updateForm({ ...form, [key]: v });
  return (
    <div className="editors">
      <form aria-label="Program form" onSubmit={(e) => e.preventDefault()}>
        <TextField label="Program" path="program" value={form.program} problems={all} onChange={field('program')} />
        <TextField label="Dataset" path="dataset" value={form.dataset} problems={all} onChange={field('dataset')} />
        <TextField label="Subject" path="subject" value={String(form.subject ?? '')} problems={all} onChange={field('subject')} />
        <label>
          Holdout <input type="number" step="0.01" value={Number(form.holdout ?? 0)} onChange={(e) => updateForm({ ...form, holdout: Number(e.target.value) })} />
          <FieldProblems path="holdout" problems={all} />
        </label>
        <BudgetFields form={form} problems={all} onChange={updateForm} />
      </form>
      <label>
        program.yaml <textarea rows={24} cols={60} value={text} onChange={(e) => updateText(e.target.value)} />
        <FieldProblems path="yaml" problems={all} />
      </label>
      <OtherProblems problems={all} />
    </div>
  );
}
