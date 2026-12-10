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
      <section>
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
      {health.data && (
        <dl>
          <dt>Stage</dt>
          <dd>{health.data.stage}</dd>
          <dt>Version</dt>
          <dd>{health.data.version}</dd>
          <dt>Status</dt>
          <dd>{health.data.status}</dd>
        </dl>
      )}
    </section>
  );
}
