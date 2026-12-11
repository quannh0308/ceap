import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent, type ReactNode } from 'react';
import { useApi } from '../api/context';
import { useProgramActions, type ExecutorConfig } from '../api/queries';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { label } from '../lib/words';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';

type ConfigRequest = components['schemas']['ExecutorConfigRequest'];

export interface Line {
  name: string;
  on?: boolean;
  detail: string;
}

type Channel = NonNullable<ExecutorConfig['ask']>['channels'][string];

function describeChannel(name: string, c: Channel): Line {
  const parts = [c.url ?? c.from ?? '', c.secretSet ? 'secret set' : '', c.enabled ? '' : c.reason ?? ''];
  return { name: label(name), on: c.enabled, detail: parts.filter(Boolean).join(', ') };
}

function describeAsk(config: ExecutorConfig): Line[] {
  if (!config.ask) return [];
  const lines = Object.entries(config.ask.channels).map(([name, c]) => describeChannel(name, c));
  return [...lines, { name: 'Approvers', detail: config.ask.approvers.join(', ') || 'anyone signed in' }];
}

const DESCRIBE: Record<string, (c: ExecutorConfig) => Line[]> = {
  ask: describeAsk,
  hold: (c) => (c.hold ? [{ name: 'Release webhook', on: c.hold.enabled, detail: c.hold.url }] : []),
  fix: (c) => (c.fix ? [{ name: 'Rerun job', on: c.fix.enabled, detail: c.fix.job }] : []),
  route: (c) => (c.route ? [{ name: 'Route webhook', on: c.route.enabled, detail: c.route.url ?? c.route.server?.url ?? '' }] : []),
};

export function describeSaved(kind: string, config: ExecutorConfig): Line[] {
  return DESCRIBE[kind]?.(config) ?? [];
}

function SavedLines({ lines }: { lines: Line[] }) {
  if (lines.length === 0) return <p className="muted">Not connected yet.</p>;
  return (
    <ul className="plain-list" aria-label="Saved connection">
      {lines.map((l) => <li key={l.name}>{l.name}: {l.on !== undefined && <Chip tone={l.on ? 'success' : 'error'}>{l.on ? 'On' : 'Off'}</Chip>} {l.detail}</li>)}
    </ul>
  );
}

function Field({ name, value, onChange, secret, example }: { name: string; value: string; onChange: (v: string) => void; secret?: boolean; example?: string }) {
  return (
    <label className="field">
      {name}
      <input type={secret ? 'password' : 'text'} autoComplete="off" placeholder={example} value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

function useSave(id: string, onDone: () => void) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async (body: ConfigRequest) => readData(await api.PUT('/programs/{id}/actions', { params: { path: { id } }, body })),
    onSuccess: (saved) => {
      client.setQueryData(['program-actions', id], saved);
      snack('Saved. CEAP tested the connection.');
      onDone();
    },
  });
}

type Values = Record<string, string>;

const FORMS: Record<string, { fields: [string, string, string, boolean?][]; build: (v: Values) => ConfigRequest }> = {
  ask: {
    fields: [['webhook', 'Webhook address', 'https://hooks.example.com/ask'], ['secret', 'Webhook signing secret', '', true], ['from', 'Email sender address', 'asks@example.com'], ['approvers', 'Who may approve the first real run (emails)', 'ana@example.com']],
    build: (v) => {
      const channels: Record<string, Record<string, string>> = {};
      if (v.from) channels.email = { from: v.from };
      if (v.webhook) channels.webhook = v.secret ? { url: v.webhook, secret: v.secret } : { url: v.webhook };
      return { ask: { channels, approvers: (v.approvers ?? '').split(',').map((a) => a.trim()).filter(Boolean) } };
    },
  },
  hold: { fields: [['url', 'Release webhook address', 'https://pay.example.com/release'], ['secret', 'Webhook signing secret', '', true]], build: (v) => ({ hold: v.secret ? { url: v.url, secret: v.secret } : { url: v.url } }) },
  fix: { fields: [['job', 'Job to rerun', 'ceap-dev-taxi-load']], build: (v) => ({ fix: { job: v.job } }) },
  route: { fields: [['url', 'Where to send the problem', 'https://hooks.example.com/issues'], ['secret', 'Webhook signing secret', '', true]], build: (v) => ({ route: v.secret ? { mode: 'webhook', url: v.url, secret: v.secret } : { mode: 'webhook', url: v.url } }) },
};

const INITIAL: Record<string, (c: ExecutorConfig) => Values> = {
  ask: (c) => {
    const ask: NonNullable<ExecutorConfig['ask']> = c.ask ?? { channels: {}, approvers: [], updatedAt: '' };
    return { webhook: ask.channels.webhook?.url ?? '', from: ask.channels.email?.from ?? '', approvers: ask.approvers.join(', ') };
  },
  hold: (c) => ({ url: c.hold?.url ?? '' }),
  fix: (c) => ({ job: c.fix?.job ?? '' }),
  route: (c) => ({ url: c.route?.url ?? '' }),
};

export function initialValues(kind: string, config: ExecutorConfig): Values {
  return INITIAL[kind]?.(config) ?? {};
}

function EditForm({ id, kind, config, onDone }: { id: string; kind: string; config: ExecutorConfig; onDone: () => void }) {
  const form = FORMS[kind];
  const [values, setValues] = useState<Values>(() => initialValues(kind, config));
  const save = useSave(id, onDone);
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate(form.build(values)); };
  return (
    <form onSubmit={submit} aria-label={`Edit ${label(kind)}`}>
      {form.fields.map(([key, name, example, secret]) => (
        <Field key={key} name={name} example={example} secret={secret} value={values[key] ?? ''} onChange={(v) => setValues({ ...values, [key]: v })} />
      ))}
      {save.isError && <ErrorState error={save.error} />}
      <div className="toolbar">
        <Button type="submit" disabled={save.isPending}>Save</Button>
        <Button variant="text" onClick={onDone}>Cancel</Button>
      </div>
    </form>
  );
}

const HELP: Record<string, string> = {
  auto_fill: 'Needs no connection. CEAP fills a value from matching rows of the same data when it is confident enough.',
  ask: 'Where CEAP sends a question. A webhook gets each question as JSON; email needs a sender address your mail service has verified.',
  hold: 'The address CEAP calls to release a held payment.',
  fix: 'The job CEAP reruns to load missing data again.',
  route: 'Where CEAP sends a problem it cannot fix itself, for example your issue tracker.',
};

export function ActionCard({ id, kind, config }: { id: string; kind: string; config: ExecutorConfig }) {
  const [editing, setEditing] = useState(false);
  const canEdit = kind in FORMS;
  const actions: ReactNode = canEdit && !editing ? <Button variant="outlined" onClick={() => setEditing(true)}>Edit {label(kind)}</Button> : null;
  return (
    <Card title={label(kind)} label={`${label(kind)} connection`} actions={actions}>
      <p className="muted">{HELP[kind] ?? 'Needs no connection here.'}</p>
      {canEdit && !editing && <SavedLines lines={describeSaved(kind, config)} />}
      {editing && <EditForm id={id} kind={kind} config={config} onDone={() => setEditing(false)} />}
    </Card>
  );
}

export function ConnectActions({ id, kinds }: { id: string; kinds: string[] }) {
  const config = useProgramActions(id);
  if (config.isPending) return <Skeleton />;
  if (config.isError) return <ErrorState error={config.error} onRetry={() => void config.refetch()} />;
  return <>{kinds.map((kind) => <ActionCard key={kind} id={id} kind={kind} config={config.data} />)}</>;
}
