import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { describeError, readData } from '../api/result';
import { useApps } from '../pages/AppsPage';

function useProgramApps(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const key = ['program-apps', id];
  const list = useQuery({ queryKey: key, queryFn: async () => readData(await api.GET('/programs/{id}/apps', { params: { path: { id } } })) });
  const write = useMutation({
    mutationFn: async ({ appId, enable }: { appId: string; enable: boolean }) => {
      const path = { params: { path: { id, appId } } };
      const result = enable ? await api.PUT('/programs/{id}/apps/{appId}', path) : await api.DELETE('/programs/{id}/apps/{appId}', path);
      if (!result.response.ok) throw new Error(describeError(result));
    },
    onSuccess: () => queries.invalidateQueries({ queryKey: key }),
  });
  return { list, write };
}

function EnableForm({ choices, onEnable, pending }: { choices: string[]; onEnable: (appId: string) => void; pending: boolean }) {
  const [choice, setChoice] = useState('');
  if (choices.length === 0) {
    return <p className="hint">Every installed app is enabled. <Link to="/apps">Install more apps in the App Store.</Link></p>;
  }
  return (
    <form className="toolbar" onSubmit={(e) => { e.preventDefault(); if (choice) onEnable(choice); }}>
      <label>
        Installed app
        <select value={choice} onChange={(e) => setChoice(e.target.value)}>
          <option value="">choose an app</option>
          {choices.map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
      </label>
      <button type="submit" disabled={pending || choice === ''}>Enable</button>
    </form>
  );
}

type Enable = { appId: string; enabledBy: string };

function EnabledList({ id, items, onDisable, pending }: { id: string; items: Enable[]; onDisable: (appId: string) => void; pending: boolean }) {
  if (items.length === 0) return <p className="empty">No app is enabled for {id}.</p>;
  return (
    <ul aria-label="Enabled apps" className="plain-list">
      {items.map((e) => (
        <li key={e.appId}>
          <Link to={`/apps/${e.appId}`}>{e.appId}</Link>, enabled by {e.enabledBy}{' '}
          <button className="secondary" onClick={() => onDisable(e.appId)} disabled={pending}>Disable {e.appId}</button>
        </li>
      ))}
    </ul>
  );
}

export function ProgramApps({ id }: { id: string }) {
  const { list, write } = useProgramApps(id);
  const apps = useApps();
  const items = list.data?.items ?? [];
  const enabled = items.map((e) => e.appId);
  const installed = (apps.data?.items ?? []).filter((a) => a.installed).map((a) => a.id);
  return (
    <section aria-label="Apps for this program" className="card">
      <h2>Apps for this program</h2>
      <p className="help">
        A program may use an app&apos;s channels and methods, written as <code>app:&lt;id&gt;/&lt;name&gt;</code>, only
        when the app is enabled here. Enabling an app for this program does not change other programs.
      </p>
      {list.isError && <p role="alert">{list.error.message}</p>}
      {list.data && <EnabledList id={id} items={items} onDisable={(appId) => write.mutate({ appId, enable: false })} pending={write.isPending} />}
      <EnableForm choices={installed.filter((a) => !enabled.includes(a))} onEnable={(appId) => write.mutate({ appId, enable: true })} pending={write.isPending} />
      {write.isError && <p role="alert">{write.error.message}</p>}
    </section>
  );
}
