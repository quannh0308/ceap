import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { useApps } from '../api/queries';
import { describeError, readData } from '../api/result';
import { readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';

function useProgramApps(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const snack = useSnackbar();
  const key = ['program-apps', id];
  const list = useQuery({ queryKey: key, queryFn: async () => readData(await api.GET('/programs/{id}/apps', { params: { path: { id } } })) });
  const write = useMutation({
    mutationFn: async ({ appId, enable }: { appId: string; enable: boolean }) => {
      const path = { params: { path: { id, appId } } };
      const result = enable ? await api.PUT('/programs/{id}/apps/{appId}', path) : await api.DELETE('/programs/{id}/apps/{appId}', path);
      if (!result.response.ok) throw new Error(describeError(result));
      return enable;
    },
    onSuccess: (enable) => { snack(enable ? 'App turned on for this program.' : 'App turned off for this program.'); void queries.invalidateQueries({ queryKey: key }); },
  });
  return { list, write };
}

function EnablePicker({ choices, onEnable, pending }: { choices: string[]; onEnable: (appId: string) => void; pending: boolean }) {
  const [choice, setChoice] = useState('');
  return (
    <form className="toolbar" onSubmit={(e) => { e.preventDefault(); if (choice) onEnable(choice); }}>
      <label className="field">Installed app
        <select value={choice} onChange={(e) => setChoice(e.target.value)}>
          <option value="">Choose an app</option>
          {choices.map((c) => <option key={c} value={c}>{readableName(c)}</option>)}
        </select>
      </label>
      <Button type="submit" variant="tonal" disabled={pending || choice === ''}>Turn on</Button>
    </form>
  );
}

function EnabledList({ enabled, pending, onDisable }: { enabled: string[]; pending: boolean; onDisable: (appId: string) => void }) {
  return (
    <ul className="plain-list" aria-label="Apps that are on">
      {enabled.map((appId) => (
        <li key={appId}><Link to={`/apps/${appId}`}>{readableName(appId)}</Link> is on. <Button variant="text" onClick={() => onDisable(appId)} disabled={pending}>Turn off {readableName(appId)}</Button></li>
      ))}
      {enabled.length === 0 && <li>No app is on for this program.</li>}
    </ul>
  );
}

export function describeAppChoice(installed: string[], enabled: string[]): string | null {
  if (installed.length === 0) return 'No app is installed yet.';
  if (installed.every((a) => enabled.includes(a))) return 'Every installed app is on for this program.';
  return null;
}

export function ProgramApps({ id }: { id: string }) {
  const { list, write } = useProgramApps(id);
  const apps = useApps();
  if (list.isPending || apps.isPending) return <Card title="Apps for this program"><Skeleton lines={2} /></Card>;
  if (list.isError) return <Card title="Apps for this program"><ErrorState error={list.error} onRetry={() => void list.refetch()} /></Card>;
  const enabled = list.data.items.map((e) => e.appId);
  const installed = (apps.data?.items ?? []).filter((a) => a.installed).map((a) => a.id);
  const note = describeAppChoice(installed, enabled);
  return (
    <Card title="Apps for this program">
      <p className="muted">An app adds more ways to ask or act. Turning one on here changes only this program.</p>
      <EnabledList enabled={enabled} pending={write.isPending} onDisable={(appId) => write.mutate({ appId, enable: false })} />
      {note ? <p className="muted">{note} <Link to="/apps">Find apps</Link></p> : <EnablePicker choices={installed.filter((a) => !enabled.includes(a))} onEnable={(appId) => write.mutate({ appId, enable: true })} pending={write.isPending} />}
      {write.isError && <ErrorState error={write.error} />}
    </Card>
  );
}
