import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { Button } from '../ui/Button';
import { DataTable, type Column } from '../ui/DataTable';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { RelativeTime } from '../ui/Text';

type Request = components['schemas']['InboxRequest'];
type Notice = components['schemas']['InboxNotice'];

function useAnswer() {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ r, status }: { r: Request; status: 'accepted' | 'declined' }) =>
      readData(await api.POST('/org/inbox/{dataset}/{needId}', { params: { path: { dataset: r.dataset, needId: r.needId } }, body: { status } })),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['org', 'inbox'] }),
  });
}

function requestColumns(answer: ReturnType<typeof useAnswer>): Column<Request>[] {
  return [
    { key: 'dataset', header: 'Dataset', render: (r) => r.dataset },
    { key: 'what', header: 'Asked for', render: (r) => r.what },
    { key: 'unit', header: 'Owning unit', render: (r) => r.unitName },
    { key: 'why', header: 'You see it as', render: (r) => (r.steward ? 'steward' : 'approver') },
    { key: 'at', header: 'Asked', render: (r) => <RelativeTime iso={r.at} /> },
    {
      key: 'act', header: 'Answer', render: (r) => (
        <span className="chip-row">
          <Button variant="tonal" onClick={() => answer.mutate({ r, status: 'accepted' })}>Accept {r.what}</Button>
          <Button variant="text" onClick={() => answer.mutate({ r, status: 'declined' })}>Decline {r.what}</Button>
        </span>
      ),
    },
  ];
}

const NOTICE_COLUMNS: Column<Notice>[] = [
  { key: 'text', header: 'Notice', render: (n) => n.text },
  { key: 'at', header: 'When', render: (n) => <RelativeTime iso={n.at} /> },
];

export function RequestsPage() {
  const api = useApi();
  const inbox = useQuery({ queryKey: ['org', 'inbox'], queryFn: async () => readData(await api.GET('/org/inbox')), retry: false });
  const answer = useAnswer();
  return (
    <div className="page">
      <PageHeader title="Requests" subtitle="Data requests on datasets you approve or steward. Approvers of the units above see them too." />
      {inbox.isPending && <Skeleton />}
      {inbox.isError && <EmptyState title="No requests here" text="Requests show once units are set up and you hold approve on a dataset or steward one." />}
      {inbox.data && (
        <>
          <Card title="Open data requests">
            <DataTable caption="Open data requests" columns={requestColumns(answer)} rows={inbox.data.requests} rowKey={(r) => `${r.dataset}:${r.needId}`} empty="No open request." />
            {answer.isError && <ErrorState error={answer.error} />}
          </Card>
          {inbox.data.notices.length > 0 && <Card title="Grant notices"><DataTable caption="Grant notices" columns={NOTICE_COLUMNS} rows={inbox.data.notices} rowKey={(n) => `${n.unit}:${n.at}:${n.text}`} /></Card>}
        </>
      )}
    </div>
  );
}
