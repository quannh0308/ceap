import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { useSession } from '../auth/session';
import type { NextStep } from '../lib/progress';
import { useProgress } from './useProgress';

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
      {health.data && <Checklist />}
    </section>
  );
}

function Checklist() {
  const progress = useProgress(true);
  if (progress.loading) return <p className="loading">Reading your progress…</p>;
  return (
    <>
      <ol aria-label="Progress" className="card checklist">
        {progress.stages.map((s) => (
          <li key={s.stage} className={s.done ? 'check-done' : 'check-todo'}>
            <span aria-hidden="true">{s.done ? '✓' : '○'}</span> {s.stage}. {s.name}: {s.done ? 'done' : 'not done'}
          </li>
        ))}
      </ol>
      {progress.next ? <NextCard step={progress.next} /> : <DoneCard />}
    </>
  );
}

function NextCard({ step }: { step: NextStep }) {
  return (
    <section aria-label="Next step" className="card next-step">
      <h2>{step.title}</h2>
      <p>{step.text}</p>
      <Link to={step.link} className="button">{step.button}</Link>
    </section>
  );
}

function DoneCard() {
  return (
    <section aria-label="Next step" className="card next-step">
      <h2>All 8 stages are done</h2>
      <p>Open Programs to preview a new version, start another live run or read the results.</p>
      <Link to="/programs" className="button">Open Programs</Link>
    </section>
  );
}
