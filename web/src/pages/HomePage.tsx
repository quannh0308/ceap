import { useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { useSession } from '../auth/session';

export function HomePage() {
  const api = useApi();
  const { idToken, signIn, error } = useSession();
  const health = useQuery({
    queryKey: ['health'],
    queryFn: async () => readData(await api.GET('/health')),
    enabled: idToken !== null,
  });
  if (!idToken) {
    return (
      <section className="card narrow">
        <h1>Sign in to CEAP</h1>
        {error && <p role="alert">{error}</p>}
        <button onClick={signIn}>Sign in</button>
      </section>
    );
  }
  return (
    <section>
      <h1>Stage 1: Deploy</h1>
      {health.isError && <p role="alert">{health.error.message}</p>}
      {health.isPending && <p className="loading">Checking the deployment…</p>}
      {health.data && (
        <dl aria-label="Deployment" className="count-tiles">
          <div><dt>Stage</dt><dd>{health.data.stage}</dd></div>
          <div><dt>Version</dt><dd>{health.data.version}</dd></div>
          <div><dt>Status</dt><dd>{health.data.status}</dd></div>
        </dl>
      )}
    </section>
  );
}
