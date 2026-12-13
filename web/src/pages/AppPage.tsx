import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { describeError, readData } from '../api/result';
import type { components } from '../api/schema';
import { describePermissions, describeProvides, describeRuntime, listCategories } from '../lib/apps';
import { readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Dialog } from '../ui/Dialog';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { RelativeTime } from '../ui/Text';
import { AppAvatar } from './AppsPage';

type AppDetail = components['schemas']['AppDetail'];
type AppConfigRequest = components['schemas']['AppConfigRequest'];

async function expectNoContent(result: { error?: unknown; response: Response }): Promise<void> {
  if (!result.response.ok) throw new Error(describeError(result));
}

function useAppWrites(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const snack = useSnackbar();
  const refresh = (text: string) => () => { snack(text); void queries.invalidateQueries({ queryKey: ['apps'] }); void queries.invalidateQueries({ queryKey: ['app', id] }); };
  const path = { params: { path: { id } } };
  return {
    install: useMutation({ mutationFn: async () => readData(await api.POST('/apps/{id}/install', path)), onSuccess: (out) => refresh(out.status === 'installing' ? 'Install started.' : 'App installed.')() }),
    uninstall: useMutation({ mutationFn: async () => expectNoContent(await api.DELETE('/apps/{id}/install', path)), onSuccess: refresh('App uninstalled.') }),
    configure: useMutation({ mutationFn: async (body: AppConfigRequest) => expectNoContent(await api.PUT('/apps/{id}/config', { ...path, body })), onSuccess: refresh('Settings saved.') }),
  };
}

function PermissionList({ app }: { app: AppDetail }) {
  const { stage } = useAppConfig();
  return <ul aria-label="Permissions" className="plain-list">{describePermissions(app.permissions, app.id, stage).map((line) => <li key={line}>{line}</li>)}</ul>;
}

function InstallPanel({ app }: { app: AppDetail }) {
  const { install } = useAppWrites(app.id);
  const [open, setOpen] = useState(false);
  if (install.data?.signingKey) {
    return <Banner tone="success" icon="check">Installed. Copy the signing key now; it is shown only once: <code>{install.data.signingKey}</code></Banner>;
  }
  return (
    <Card title="Install" label="Install">
      <p>Installing adds the app to this CEAP. No program uses it until you turn it on for that program.</p>
      <Button onClick={() => setOpen(true)}>Install</Button>
      {install.isError && <ErrorState error={install.error} />}
      <Dialog title={`Install ${readableName(app.id)}?`} open={open} confirmLabel="Install" busy={install.isPending} onClose={() => setOpen(false)} onConfirm={() => { install.mutate(); setOpen(false); }}>
        <p>It gets this access:</p>
        <PermissionList app={app} />
      </Dialog>
    </Card>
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
      <p className="muted">Secret values are stored safely and never shown again. Leave a secret empty to keep it.</p>
      {app.config.map((k) => (
        <label key={k.key} className="field">{readableName(k.key)}{k.secret ? ` (secret, ${setSecrets.includes(k.key) ? 'set' : 'not set'})` : ''}
          <input type={k.secret ? 'password' : 'text'} autoComplete="off" value={form[k.key] ?? ''} onChange={(e) => setForm({ ...form, [k.key]: e.target.value })} />
        </label>
      ))}
      <Button type="submit" disabled={configure.isPending}>Save settings</Button>
      {configure.isError && <ErrorState error={configure.error} />}
    </form>
  );
}

function UninstallPanel({ app }: { app: AppDetail }) {
  const { uninstall } = useAppWrites(app.id);
  const [open, setOpen] = useState(false);
  return (
    <Card title="Uninstall" label="Uninstall">
      <Button variant="outlined" onClick={() => setOpen(true)}>Uninstall</Button>
      {uninstall.isError && <ErrorState error={uninstall.error} />}
      <Dialog title={`Uninstall ${readableName(app.id)}?`} open={open} confirmLabel="Uninstall" busy={uninstall.isPending} onClose={() => setOpen(false)} onConfirm={() => { uninstall.mutate(); setOpen(false); }}>
        <p>It is turned off in every program, its data schedules stop and its secret settings are deleted.</p>
      </Dialog>
    </Card>
  );
}

function InstalledPanels({ app }: { app: AppDetail }) {
  const at = app.installed?.installedAt ?? '';
  return (
    <>
      <Banner tone="success" icon="check">{app.installedByDefault ? 'Installed by default by CEAP' : `Installed by ${app.installed?.installedBy ?? ''}`}{at && <>, <RelativeTime iso={at} /></>}. Turn it on for a program in that program&apos;s Setup tab.</Banner>
      <Card title="Settings" label="Settings card"><ConfigForm app={app} /></Card>
      <UninstallPanel app={app} />
    </>
  );
}

function FailedInstall({ app, cleanup }: { app: AppDetail; cleanup: boolean }) {
  const left = cleanup ? ' Some parts could not be removed; check the stage dashboard.' : ' Everything it created was removed, so you can try again.';
  const step = app.installed?.failedStep ?? 'unknown';
  const reason = app.installed?.reason ?? 'no reason given';
  return (
    <>
      <Banner tone="error" icon="error">Install failed at step {step}: {reason}.{left}</Banner>
      <InstallPanel app={app} />
    </>
  );
}

function InstallState({ app }: { app: AppDetail }) {
  const status = app.installed?.status;
  if (status === 'installing') return <Banner tone="info" icon="schedule">Installing. CEAP is creating the app&apos;s stack and keys; this page updates by itself.</Banner>;
  if (status === 'failed' || status === 'failed_cleanup') return <FailedInstall app={app} cleanup={status === 'failed_cleanup'} />;
  return app.installed ? <InstalledPanels app={app} /> : <InstallPanel app={app} />;
}

function AppDetailView({ app }: { app: AppDetail }) {
  const categories = listCategories(app.provides);
  return (
    <>
      <PageHeader title={readableName(app.id)} subtitle={app.summary}>
        <div className="chip-row"><AppAvatar categories={categories} />{categories.map((c) => <Chip key={c}>{c}</Chip>)}{app.installedByDefault && !app.disabled && <Chip tone="success">Installed by default</Chip>}</div>
      </PageHeader>
      <Card title="What it adds">
        <ul className="plain-list">{describeProvides(app.provides).map((line) => <li key={line}>{line}</li>)}</ul>
        <p className="muted">{describeRuntime(app.runtime)}. Version {app.version} from {app.publisher}.</p>
        {app.costPerRun && <p>Cost per run: {app.costPerRun}</p>}
      </Card>
      <Card title="What it may access"><PermissionList app={app} /></Card>
      <InstallState app={app} />
    </>
  );
}

export function AppPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const pollMs = useAppConfig().pollMs ?? 5000;
  const app = useQuery({
    queryKey: ['app', id], queryFn: async () => readData(await api.GET('/apps/{id}', { params: { path: { id } } })),
    refetchInterval: (q) => (q.state.data?.installed?.status === 'installing' ? pollMs : false),
  });
  return (
    <div className="page">
      <Link to="/apps" className="back-link"><Icon name="back" size={18} /> Apps</Link>
      {app.isPending && <Skeleton />}
      {app.isError && <ErrorState error={app.error} onRetry={() => void app.refetch()} />}
      {app.data && <AppDetailView app={app.data} />}
    </div>
  );
}
