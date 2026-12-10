import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import { registerAndUpload } from './upload';

const DONE = ['READY', 'FAILED'];

function DatasetStatus({ id, pollMs }: { id: string; pollMs: number }) {
  const api = useApi();
  const status = useQuery({
    queryKey: ['dataset', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })),
    refetchInterval: (query) => (DONE.includes(query.state.data?.status ?? '') ? false : pollMs),
  });
  const data = status.data;
  return (
    <p role="status">
      Status: {data?.status ?? 'PENDING_UPLOAD'}
      {data?.status === 'FAILED' && data.reason ? `: ${data.reason}` : ''}
      {data?.status === 'READY' && <Link to={`/datasets/${id}`}> Confirm the columns</Link>}
    </p>
  );
}

export function UploadPage() {
  const api = useApi();
  const pollMs = useAppConfig().pollMs ?? 2000;
  const [id, setId] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const upload = useMutation({ mutationFn: (f: File) => registerAndUpload(api, id, f) });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (file) upload.mutate(file);
  };
  return (
    <section>
      <h1>Stage 2: Upload a file</h1>
      <form onSubmit={submit}>
        <label>
          Dataset id <input value={id} onChange={(e) => setId(e.target.value)} required />
        </label>
        <label>
          File <input type="file" accept=".csv,.parquet" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
        </label>
        <button type="submit" disabled={!file || upload.isPending}>
          Upload
        </button>
      </form>
      {upload.isError && (
        <p role="alert">
          {upload.error.message} <button onClick={() => file && upload.mutate(file)}>Retry</button>
        </p>
      )}
      {upload.isSuccess && <DatasetStatus id={id} pollMs={pollMs} />}
    </section>
  );
}
