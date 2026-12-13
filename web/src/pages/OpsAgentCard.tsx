import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { Button } from '../ui/Button';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';

export function formatRate(rate: number | undefined, decided: number): string {
  if (rate === undefined || decided === 0) return 'No decisions in the last 30 days';
  return `${Math.round(rate * 100)}% of ${decided} proposals accepted in the last 30 days`;
}

export function OpsAgentCard() {
  const api = useApi();
  const client = useQueryClient();
  const settings = useQuery({ queryKey: ['agent'], queryFn: async () => readData(await api.GET('/agent')) });
  const toggle = useMutation({
    mutationFn: async (enabled: boolean) => readData(await api.PUT('/agent', { body: { enabled } })),
    onSuccess: (data) => client.setQueryData(['agent'], data),
  });
  if (settings.isPending) return <Skeleton lines={2} />;
  if (settings.isError) return <ErrorState error={settings.error} onRetry={() => void settings.refetch()} />;
  const s = settings.data;
  return (
    <Card title="Operations agent">
      <p>
        When something needs you (a failed run, a turned-off connection, a failed install), the agent reads the run, the program and the
        dataset with read-only tools and suggests one change. It never changes anything itself: you accept or dismiss each proposal on Home.
      </p>
      <dl className="facts">
        <div><dt>Status</dt><dd>{s.enabled ? 'On' : 'Off'}</dd></div>
        <div><dt>Spent today</dt><dd>${s.spentTodayUsd.toFixed(4)} of ${s.budgetUsd.toFixed(2)} a day</dd></div>
        <div><dt>Accept rate</dt><dd>{formatRate(s.acceptRate30d, s.decided30d)}</dd></div>
      </dl>
      {toggle.isError && <ErrorState error={toggle.error} />}
      <Button variant={s.enabled ? 'outlined' : 'filled'} disabled={toggle.isPending} onClick={() => toggle.mutate(!s.enabled)}>
        {s.enabled ? 'Turn the agent off' : 'Turn the agent on'}
      </Button>
    </Card>
  );
}
