import { useMutation } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { useDataset } from '../api/queries';
import { label } from '../lib/words';
import { Button, LinkButton } from '../ui/Button';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, PageHeader } from '../ui/Surfaces';
import { registerAndUpload } from './upload';

export function nameFromFile(fileName: string): string {
  const base = fileName.replace(/\.[^.]+$/, '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+/, '').replace(/_+$/, '');
  return (base.length >= 2 ? base : `data_${base}`).slice(0, 40);
}

const NEXT_STEPS = ['CEAP loads the file into your data store.', 'It reads each column and suggests what it means.', 'You check those meanings and confirm them. Then a program can use the data.'];

function UploadStatus({ id }: { id: string }) {
  const pollMs = useAppConfig().pollMs ?? 2000;
  const dataset = useDataset(id, pollMs);
  const status = dataset.data?.status ?? 'PENDING_UPLOAD';
  if (status === 'FAILED') return <Banner tone="error" icon="error">Loading failed: {dataset.data?.reason ?? 'no reason given'}</Banner>;
  if (status !== 'READY') return <Banner tone="info" icon="schedule">Uploaded. {label(status)}&hellip;</Banner>;
  return (
    <Banner tone="success" icon="check" action={<LinkButton to={`/data/${id}?tab=columns`}>Check the columns</LinkButton>}>
      The file is ready. Next, check what each column means.
    </Banner>
  );
}

export function UploadPage() {
  const api = useApi();
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState('');
  const upload = useMutation({ mutationFn: (f: File) => registerAndUpload(api, name, f) });
  const pick = (f: File | null) => { setFile(f); if (f) setName(nameFromFile(f.name)); };
  const submit = (e: FormEvent) => { e.preventDefault(); if (file) upload.mutate(file); };
  return (
    <div className="page">
      <Link to="/data" className="back-link"><Icon name="back" size={18} /> Data</Link>
      <PageHeader title="Upload a file" subtitle="A CSV or Parquet file up to 1 GB, with one header row." />
      <Card title="Your file">
        <form onSubmit={submit} aria-label="Upload a file">
          <label className="field">File (.csv or .parquet)<input type="file" accept=".csv,.parquet" onChange={(e) => pick(e.target.files?.[0] ?? null)} /></label>
          <label className="field">Name in CEAP
            <input value={name} pattern="[a-z][a-z0-9_]{1,39}" onChange={(e) => setName(e.target.value)} />
            <span className="field-hint">Lower case letters, digits and _. Upload a file with the same name again to add a new version.</span>
          </label>
          <Button type="submit" icon="upload" disabled={!file || upload.isPending}>Upload</Button>
        </form>
        {upload.isError && <ErrorState error={upload.error} onRetry={() => file && upload.mutate(file)} />}
        {upload.isSuccess && <UploadStatus id={name} />}
      </Card>
      <Card title="What happens next">
        <ol className="plain-list">{NEXT_STEPS.map((s) => <li key={s}>{s}</li>)}</ol>
      </Card>
    </div>
  );
}
