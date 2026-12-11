import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { parse } from 'yaml';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { ProgramApps } from '../components/ProgramApps';
import { readActionKinds, type GoalSpec } from '../lib/goal';
import { isProblems, programToYaml, readBudget, writeBudget, yamlToProgram, type ProgramForm } from '../lib/programYaml';

type ConfigRequest = components['schemas']['ExecutorConfigRequest'];
type Config = components['schemas']['ExecutorConfig'];

interface StatusLine {
  name: string;
  enabled: boolean;
  reason?: string | null;
  secretSet?: boolean;
}

export function buildStatusLines(config: Config): StatusLine[] {
  const asks = Object.entries(config.ask?.channels ?? {}).map(([name, c]) => ({ name: `ask ${name}`, enabled: c.enabled, reason: c.reason, secretSet: c.secretSet }));
  const fix = config.fix ? [{ name: 'fix', enabled: config.fix.enabled, reason: config.fix.reason }] : [];
  const route = config.route ? [{ name: 'route', enabled: config.route.enabled, reason: config.route.reason, secretSet: config.route.secretSet }] : [];
  const hold = config.hold ? [{ name: 'hold', enabled: config.hold.enabled, reason: config.hold.reason, secretSet: config.hold.secretSet }] : [];
  return [...asks, ...hold, ...fix, ...route];
}

function describeLine(line: StatusLine): string {
  const state = line.enabled ? 'enabled' : `disabled: ${line.reason ?? ''}`;
  const secret = line.secretSet === undefined ? '' : ` (secret ${line.secretSet ? 'set' : 'not set'})`;
  return `${line.name}: ${state}${secret}`;
}

function ConfigResult({ config }: { config: Config }) {
  return (
    <ul aria-label="Executor status">
      {buildStatusLines(config).map((line) => (
        <li key={line.name}>{describeLine(line)}</li>
      ))}
      {config.route?.test && <li>route test call: {config.route.test.ok ? 'ok' : 'failed'}</li>}
      {config.ask && <li>approvers: {config.ask.approvers.join(', ') || 'none'}</li>}
    </ul>
  );
}

function useSaveConfig(id: string) {
  const api = useApi();
  return useMutation({
    mutationFn: async (body: ConfigRequest) => readData(await api.PUT('/programs/{id}/actions', { params: { path: { id } }, body })),
  });
}

interface FieldProps {
  label: string;
  value: string;
  onChange: (v: string) => void;
  secret?: boolean;
  example?: string;
}

function Field({ label, value, onChange, secret, example }: FieldProps) {
  return (
    <label>
      {label} <input type={secret ? 'password' : 'text'} autoComplete="off" placeholder={example} value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

function ConfigForm({ title, hint, onSubmit, children }: { title: string; hint: string; onSubmit: () => void; children: ReactNode }) {
  return (
    <form aria-label={title} onSubmit={(e) => { e.preventDefault(); onSubmit(); }}>
      <h2>{title}</h2>
      <p className="hint">{hint}</p>
      {children}
      <button type="submit">Save {title}</button>
    </form>
  );
}

const ASK_HINT =
  'Where CEAP sends a question. Email needs a sender address verified in Amazon SES, for example asks@example.com. A webhook works without it: CEAP posts each ask as JSON to the URL, for example https://hooks.example.com/ask. Approvers may approve the first live run.';

function AskForm({ id }: { id: string }) {
  const save = useSaveConfig(id);
  const [from, setFrom] = useState('');
  const [url, setUrl] = useState('');
  const [secret, setSecret] = useState('');
  const [approvers, setApprovers] = useState('');
  const submit = () => {
    const channels: Record<string, Record<string, string>> = {};
    if (from) channels.email = { from };
    if (url) channels.webhook = secret ? { url, secret } : { url };
    save.mutate({ ask: { channels, approvers: approvers.split(',').map((a) => a.trim()).filter(Boolean) } });
    setSecret('');
  };
  return (
    <ConfigForm title="ask" hint={ASK_HINT} onSubmit={submit}>
      <Field label="Email from" value={from} onChange={setFrom} example="asks@example.com" />
      <Field label="Ask webhook URL" value={url} onChange={setUrl} example="https://hooks.example.com/ask" />
      <Field label="Ask webhook secret" value={secret} onChange={setSecret} secret />
      <Field label="Approvers" value={approvers} onChange={setApprovers} example="ana@example.com, ben@example.com" />
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <ConfigResult config={save.data} />}
    </ConfigForm>
  );
}

function HoldForm({ id }: { id: string }) {
  const save = useSaveConfig(id);
  const [url, setUrl] = useState('');
  const [secret, setSecret] = useState('');
  const submit = () => {
    save.mutate({ hold: secret ? { url, secret } : { url } });
    setSecret('');
  };
  return (
    <ConfigForm title="hold" hint="The HTTPS URL CEAP calls to release a held item, for example https://pay.example.com/release." onSubmit={submit}>
      <Field label="Release webhook URL" value={url} onChange={setUrl} example="https://pay.example.com/release" />
      <Field label="Release webhook secret" value={secret} onChange={setSecret} secret />
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <ConfigResult config={save.data} />}
    </ConfigForm>
  );
}

function FixForm({ id }: { id: string }) {
  const save = useSaveConfig(id);
  const [job, setJob] = useState('');
  return (
    <ConfigForm title="fix" hint="The Glue job CEAP reruns to fix a gap; its name starts with ceap-, for example ceap-dev-taxi-load." onSubmit={() => save.mutate({ fix: { job } })}>
      <Field label="Glue job" value={job} onChange={setJob} example="ceap-dev-taxi-load" />
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <ConfigResult config={save.data} />}
    </ConfigForm>
  );
}

function RouteForm({ id }: { id: string }) {
  const save = useSaveConfig(id);
  const [url, setUrl] = useState('');
  const [secret, setSecret] = useState('');
  const submit = () => {
    save.mutate({ route: secret ? { mode: 'webhook', url, secret } : { mode: 'webhook', url } });
    setSecret('');
  };
  return (
    <ConfigForm title="route" hint="The HTTPS URL that gets each gap CEAP cannot close itself, for example https://hooks.example.com/issues. CEAP makes a test call when you save." onSubmit={submit}>
      <Field label="Route webhook URL" value={url} onChange={setUrl} example="https://hooks.example.com/issues" />
      <Field label="Route webhook secret" value={secret} onChange={setSecret} secret />
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <ConfigResult config={save.data} />}
    </ConfigForm>
  );
}

export function applyLimits(form: ProgramForm, holdout: string, budgets: Record<string, string>): ProgramForm {
  let next: ProgramForm = holdout === '' ? form : { ...form, holdout: Number(holdout) };
  for (const [name, value] of Object.entries(budgets)) next = writeBudget(next, name, Number(value));
  return next;
}

function readProgramForm(specYaml?: string): ProgramForm | null {
  const parsed = specYaml === undefined ? null : yamlToProgram(specYaml);
  return parsed && !isProblems(parsed) ? parsed : null;
}

function LimitsForm({ id }: { id: string }) {
  const api = useApi();
  const program = useQuery({ queryKey: ['program', id], queryFn: async () => readData(await api.GET('/programs/{id}', { params: { path: { id } } })) });
  const form = readProgramForm(program.data?.specYaml);
  const [holdout, setHoldout] = useState<string>('');
  const [budgets, setBudgets] = useState<Record<string, string>>({});
  const save = useMutation({
    mutationFn: async () => {
      const next = applyLimits(form as ProgramForm, holdout, budgets);
      return readData(await api.POST('/programs', { body: { specYaml: programToYaml(next), gapsSql: program.data?.gapsSql ?? '' } }));
    },
  });
  if (!form) return null;
  return (
    <ConfigForm title="budgets and holdout" hint="Saving makes a new program version. The holdout share is from 0.05 to 0.5, for example 0.1." onSubmit={() => save.mutate()}>
      <Field label="Holdout share" value={holdout === '' ? String(form.holdout ?? '') : holdout} onChange={setHoldout} />
      {Object.entries(readBudget(form)).map(([name, value]) => (
        <Field key={name} label={name} value={budgets[name] ?? String(value)} onChange={(v) => setBudgets({ ...budgets, [name]: v })} />
      ))}
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <p role="status">Saved as version {save.data.version}</p>}
    </ConfigForm>
  );
}

function AutoFillCard() {
  return (
    <section aria-label="auto_fill" className="card">
      <h2>auto_fill</h2>
      <p className="hint">auto_fill needs no connection. CEAP fills the gap from matching rows of the same dataset when it is confident enough.</p>
    </section>
  );
}

const FORMS: Record<string, (props: { id: string }) => ReactNode> = {
  auto_fill: AutoFillCard,
  ask: AskForm,
  hold: HoldForm,
  fix: FixForm,
  route: RouteForm,
};

function ActionCards({ id }: { id: string }) {
  const api = useApi();
  const program = useQuery({ queryKey: ['program', id], queryFn: async () => readData(await api.GET('/programs/{id}', { params: { path: { id } } })) });
  if (program.isError) return <p role="alert">{program.error.message}</p>;
  if (!program.data) return <p className="loading">Loading the program…</p>;
  const kinds = readActionKinds(parse(program.data.specYaml) as GoalSpec);
  if (kinds.length === 0) return <p className="muted">The program has no actions.</p>;
  return (
    <>
      {kinds.map((kind) => {
        const Form = FORMS[kind];
        return Form ? <Form key={kind} id={id} /> : <p key={kind} className="muted">{kind} needs no connection here.</p>;
      })}
    </>
  );
}

export function ActionsPage() {
  const { id = '' } = useParams();
  return (
    <section>
      <h1>Stage 6: Connect actions for {id}</h1>
      <p className="help">
        Each action in the program needs a place to act. Only the action kinds this program uses are shown. CEAP
        tests each connection when you save it and keeps a failed one disabled, with the reason.
      </p>
      <ActionCards id={id} />
      <ProgramApps id={id} />
      <LimitsForm id={id} />
    </section>
  );
}
