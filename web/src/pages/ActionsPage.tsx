import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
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

function Field({ label, value, onChange, secret }: { label: string; value: string; onChange: (v: string) => void; secret?: boolean }) {
  return (
    <label>
      {label} <input type={secret ? 'password' : 'text'} autoComplete="off" value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

function ConfigForm({ title, onSubmit, children }: { title: string; onSubmit: () => void; children: ReactNode }) {
  return (
    <form aria-label={title} onSubmit={(e) => { e.preventDefault(); onSubmit(); }}>
      <h2>{title}</h2>
      {children}
      <button type="submit">Save {title}</button>
    </form>
  );
}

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
    <ConfigForm title="ask" onSubmit={submit}>
      <Field label="Email from" value={from} onChange={setFrom} />
      <Field label="Ask webhook URL" value={url} onChange={setUrl} />
      <Field label="Ask webhook secret" value={secret} onChange={setSecret} secret />
      <Field label="Approvers" value={approvers} onChange={setApprovers} />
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
    <ConfigForm title="hold" onSubmit={submit}>
      <Field label="Release webhook URL" value={url} onChange={setUrl} />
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
    <ConfigForm title="fix" onSubmit={() => save.mutate({ fix: { job } })}>
      <Field label="Glue job" value={job} onChange={setJob} />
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
    <ConfigForm title="route" onSubmit={submit}>
      <Field label="Route webhook URL" value={url} onChange={setUrl} />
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
    <ConfigForm title="budgets and holdout" onSubmit={() => save.mutate()}>
      <Field label="Holdout share" value={holdout === '' ? String(form.holdout ?? '') : holdout} onChange={setHoldout} />
      {Object.entries(readBudget(form)).map(([name, value]) => (
        <Field key={name} label={name} value={budgets[name] ?? String(value)} onChange={(v) => setBudgets({ ...budgets, [name]: v })} />
      ))}
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <p role="status">Saved as version {save.data.version}</p>}
    </ConfigForm>
  );
}

export function ActionsPage() {
  const { id = '' } = useParams();
  return (
    <section>
      <h1>Stage 6: Connect actions for {id}</h1>
      <AskForm id={id} />
      <HoldForm id={id} />
      <FixForm id={id} />
      <RouteForm id={id} />
      <LimitsForm id={id} />
    </section>
  );
}
