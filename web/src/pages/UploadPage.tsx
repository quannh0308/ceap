import { useMutation } from '@tanstack/react-query';
import { useRef, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { useDataset } from '../api/queries';
import { label } from '../lib/words';
import { Button, LinkButton } from '../ui/Button';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, PageHeader } from '../ui/Surfaces';
import { TabPanel, Tabs, useTab } from '../ui/Tabs';
import { AddFromS3, AddFromUrl } from './AddFromSource';
import { cancelUpload } from '../lib/multipart';
import { registerAndUpload } from './upload';

export function nameFromFile(fileName: string): string {
  const base = fileName.replace(/\.[^.]+$/, '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+/, '').replace(/_+$/, '');
  return (base.length >= 2 ? base : `data_${base}`).slice(0, 40);
}

const NEXT_STEPS = ['CEAP loads the data into your data store.', 'It reads each column and suggests what it means.', 'You check those meanings and confirm them. Then a program can use the data.'];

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

const ADD_TABS = [{ id: 'upload', label: 'Upload' }, { id: 's3', label: 'From S3' }, { id: 'url', label: 'From a URL' }];
const SUBTITLES: Record<string, string> = {
  upload: 'A CSV or Parquet file with one header row. A file over 1 GB goes up in parts.',
  s3: 'CSV or Parquet files under an S3 prefix. CEAP copies them inside AWS; nothing passes through your computer.',
  url: 'One CSV or Parquet file at an https address. CEAP fetches it inside AWS.',
};

export function UploadPage() {
  const [tab, setTab] = useTab(ADD_TABS);
  return (
    <div className="page">
      <Link to="/data" className="back-link"><Icon name="back" size={18} /> Data</Link>
      <PageHeader title="Add data" subtitle={SUBTITLES[tab]} />
      <Tabs tabs={ADD_TABS} current={tab} onSelect={setTab} label="Ways to add data" />
      <TabPanel id={tab}>
        {tab === 'upload' && <UploadFile />}
        {tab === 's3' && <AddFromS3 />}
        {tab === 'url' && <AddFromUrl />}
      </TabPanel>
      <Card title="What happens next">
        <ol className="plain-list">{NEXT_STEPS.map((s) => <li key={s}>{s}</li>)}</ol>
      </Card>
    </div>
  );
}

type Parts = { version: number; done: number; total: number };

/** useUpload uploads the file and, for an upload in parts, keeps its progress and a cancel that stops the parts and deletes the upload. */
function useUpload(name: string) {
  const api = useApi();
  const [parts, setParts] = useState<Parts | null>(null);
  const stop = useRef<AbortController | null>(null);
  const upload = useMutation({
    mutationFn: (f: File) => {
      stop.current = new AbortController();
      setParts(null);
      return registerAndUpload(api, name, f, {
        signal: stop.current.signal,
        onStart: (version, inParts) => setParts(inParts ? { version, done: 0, total: 0 } : null),
        onProgress: (done, total) => setParts((p) => (p ? { ...p, done, total } : p)),
      });
    },
  });
  const cancel = useMutation({ mutationFn: async (version: number) => { stop.current?.abort(); await cancelUpload(api, name, version); } });
  return { upload, cancel, parts };
}

function PartsProgress({ parts, cancel }: { parts: Parts; cancel: ReturnType<typeof useUpload>['cancel'] }) {
  return (
    <Banner tone="info" icon="schedule" action={<Button onClick={() => cancel.mutate(parts.version)} disabled={cancel.isPending}>Cancel upload</Button>}>
      {parts.total ? `Part ${parts.done} of ${parts.total} uploaded.` : 'Starting the upload in parts.'}
    </Banner>
  );
}

function UploadFile() {
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState('');
  const state = useUpload(name);
  const { upload } = state;
  const pick = (f: File | null) => { setFile(f); if (f) setName(nameFromFile(f.name)); };
  const submit = (e: FormEvent) => { e.preventDefault(); if (file) upload.mutate(file); };
  return (
    <Card title="Your file">
      <form onSubmit={submit} aria-label="Upload a file">
        <label className="field">File (.csv or .parquet)<input type="file" accept=".csv,.parquet" onChange={(e) => pick(e.target.files?.[0] ?? null)} /></label>
        <label className="field">Name in CEAP
          <input value={name} pattern="[a-z][a-z0-9_]{1,39}" onChange={(e) => setName(e.target.value)} />
          <span className="field-hint">Lower case letters, digits and _. Upload a file with the same name again to add a new version.</span>
        </label>
        <Button type="submit" icon="upload" disabled={!file || upload.isPending}>Upload</Button>
      </form>
      <UploadOutcome name={name} state={state} retry={() => file && upload.mutate(file)} />
    </Card>
  );
}

function UploadOutcome({ name, state: { upload, cancel, parts }, retry }: { name: string; state: ReturnType<typeof useUpload>; retry: () => void }) {
  if (cancel.isSuccess) return <Banner tone="info" icon="info">The upload is cancelled. Nothing was kept.</Banner>;
  if (cancel.isError) return <ErrorState error={cancel.error} />;
  if (parts && upload.isPending) return <PartsProgress parts={parts} cancel={cancel} />;
  if (upload.isError) return <ErrorState error={upload.error} onRetry={retry} />;
  return upload.isSuccess ? <UploadStatus id={name} /> : null;
}
