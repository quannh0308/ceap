import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { describeError, readData } from '../api/result';
import type { components } from '../api/schema';
import { describePermissions, describeProvides, describeRuntime } from '../lib/apps';

type AppDetail = components['schemas']['AppDetail'];
type AppConfigRequest = components['schemas']['AppConfigRequest'];

async function expectNoContent(result: { error?: unknown; response: Response }): Promise<void> {
  if (!result.response.ok) throw new Error(describeError(result));
}

function useAppWrites(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const refresh = () => Promise.all([queries.invalidateQueries({ queryKey: ['apps'] }), queries.invalidateQueries({ queryKey: ['app', id] })]);
  const path = { params: { path: { id } } };
  return {
    install: useMutation({ mutationFn: async () => readData(await api.POST('/apps/{id}/install', path)), onSuccess: refresh }),
    uninstall: useMutation({ mutationFn: async () => expectNoContent(await api.DELETE('/apps/{id}/install', path)), onSuccess: refresh }),
    configure: useMutation({ mutationFn: async (body: AppConfigRequest) => expectNoContent(await api.PUT('/apps/{id}/config', { ...path, body })), onSuccess: refresh }),
  };
}

function PermissionList({ app }: { app: AppDetail }) {
  const { stage } = useAppConfig();
  return (
    <ul aria-label="Permissions">
      {describePermissions(app.permissions, app.id, stage).map((line) => <li key={line}>{line}</li>)}
    </ul>
  );
}

function InstallPanel({ app }: { app: AppDetail }) {
  const { install } = useAppWrites(app.id);
  const [confirming, setConfirming] = useState(false);
  if (install.data?.signingKey) {
    return <p role="status">Installed. Copy the signing key now, it is shown only once: <code>{install.data.signingKey}</code></p>;
  }
  return (
    <section aria-label="Install" className="card">
      <h2>Install</h2>
      {!confirming && <button onClick={() => setConfirming(true)}>Install</button>}
      {confirming && (
        <>
          <p>Installing {app.id} gives it this access in this stage:</p>
          <PermissionList app={app} />
          <div className="toolbar">
            <button onClick={() => install.mutate()} disabled={install.isPending}>Confirm install</button>
            <button className="secondary" onClick={() => setConfirming(false)}>Cancel</button>
          </div>
        </>
      )}
      {install.isError && <p role="alert">{install.error.message}</p>}
    </section>
  );
}

function buildConfigBody(app: AppDetail, form: Record<string, string>): AppConfigRequest {
  const values: Record<string, string> = {};
  const secrets: Record<string, string> = {};
  for (const k of app.config) {
    const v = (form[k.key] ?? '').trim();
    if (v !== '') (k.secret ? secrets : values)[k.key] = v;
  }
  return { values, secrets };
}

function ConfigField({ name, secret, isSet, value, onChange }: { name: string; secret: boolean; isSet: boolean; value: string; onChange: (v: string) => void }) {
  const hint = secret ? ` (secret, write-only, ${isSet ? 'set' : 'not set'})` : '';
  return (
    <label>
      {name}{hint}
      <input type={secret ? 'password' : 'text'} autoComplete="off" value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

function ConfigForm({ app }: { app: AppDetail }) {
  const { configure } = useAppWrites(app.id);
  const [form, setForm] = useState<Record<string, string>>(() => ({ ...(app.installed?.config ?? {}) }));
  const setSecrets = app.installed?.secretsSet ?? [];
  if (app.config.length === 0) return <p className="muted">This app has no settings.</p>;
  const save = (e: FormEvent) => {
    e.preventDefault();
    const body = buildConfigBody(app, form);
    configure.mutate(body, { onSuccess: () => setForm({ ...body.values }) });
  };
  return (
    <form aria-label="Settings" onSubmit={save}>
      <p className="hint">Secret values are stored in the secret store and never shown again. Leave a secret empty to keep its current value.</p>
      {app.config.map((k) => (
        <ConfigField key={k.key} name={k.key} secret={k.secret} isSet={setSecrets.includes(k.key)} value={form[k.key] ?? ''}
          onChange={(v) => setForm({ ...form, [k.key]: v })} />
      ))}
      <button type="submit" disabled={configure.isPending}>Save settings</button>
      {configure.isSuccess && <p role="status">Settings saved.</p>}
      {configure.isError && <p role="alert">{configure.error.message}</p>}
    </form>
  );
}

function UninstallPanel({ app }: { app: AppDetail }) {
  const { uninstall } = useAppWrites(app.id);
  const [confirming, setConfirming] = useState(false);
  return (
    <section aria-label="Uninstall" className="card">
      <h2>Uninstall</h2>
      {!confirming && <button className="secondary" onClick={() => setConfirming(true)}>Uninstall</button>}
      {confirming && (
        <>
          <p>Uninstalling disables {app.id} in every program, removes its data connector schedules and deletes its secret settings.</p>
          <div className="toolbar">
            <button onClick={() => uninstall.mutate()} disabled={uninstall.isPending}>Confirm uninstall</button>
            <button className="secondary" onClick={() => setConfirming(false)}>Cancel</button>
          </div>
        </>
      )}
      {uninstall.isError && <p role="alert">{uninstall.error.message}</p>}
    </section>
  );
}

function InstalledPanels({ app }: { app: AppDetail }) {
  return (
    <>
      <p role="status">Installed by {app.installed?.installedBy} at {app.installed?.installedAt}. Enable it for a program on that program&apos;s Connect actions page.</p>
      <section aria-label="Settings card" className="card">
        <h2>Settings</h2>
        <ConfigForm app={app} />
      </section>
      <UninstallPanel app={app} />
    </>
  );
}

function AppDetailView({ app }: { app: AppDetail }) {
  return (
    <>
      <p>{app.summary}</p>
      <dl className="kv-list">
        <div><dt>Version</dt><dd>{app.version} from {app.publisher}</dd></div>
        <div><dt>How it runs</dt><dd>{describeRuntime(app.runtime)}</dd></div>
        <div><dt>Settings</dt><dd>{app.config.map((k) => `${k.key}${k.secret ? ' (secret)' : ''}`).join(', ') || 'none'}</dd></div>
      </dl>
      <h2>What it provides</h2>
      <ul>{describeProvides(app.provides).map((line) => <li key={line}>{line}</li>)}</ul>
      <h2>What it may access</h2>
      <PermissionList app={app} />
      {app.installed ? <InstalledPanels app={app} /> : <InstallPanel app={app} />}
    </>
  );
}

export function AppPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const app = useQuery({ queryKey: ['app', id], queryFn: async () => readData(await api.GET('/apps/{id}', { params: { path: { id } } })) });
  return (
    <section>
      <p><Link to="/apps">App Store</Link></p>
      <h1>{id}</h1>
      {app.isPending && <p className="loading">Loading the app…</p>}
      {app.isError && <p role="alert">{app.error.message}</p>}
      {app.data && <AppDetailView app={app.data} />}
    </section>
  );
}
