import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { useDataset } from '../api/queries';
import { compact, count, money } from '../lib/format';
import { label } from '../lib/words';
import { Button, LinkButton } from '../ui/Button';
import { Banner, Card, ErrorState } from '../ui/Surfaces';

type Source = components['schemas']['Source'];
type SourceRegistration = components['schemas']['SourceRegistration'];
type Import = components['schemas']['Import'];

const ID_PATTERN = '[a-z][a-z0-9_]{1,39}';

function SourceCheck({ source }: { source: Source }) {
  const check = source.check;
  if (!check) return <p className="muted">Not checked yet. The check lists one key and reads one object as the copier.</p>;
  if (check.ok && check.problems.length === 0) return <Banner tone="success" icon="check">The copier can read {check.sampleKey}.</Banner>;
  return (
    <Banner tone={check.ok ? 'info' : 'error'} icon={check.ok ? 'info' : 'error'}>
      <ul className="plain-list" aria-label="Check result">{check.problems.map((p) => <li key={p}>{p}</li>)}</ul>
    </Banner>
  );
}

function SourcePolicy({ source }: { source: Source }) {
  if (!source.policy) return null;
  return (
    <div>
      <p>Add these statements to the bucket policy of {source.bucket}, and the key statement to its KMS key when the bucket uses SSE-KMS. They let CEAP&rsquo;s copier read {source.prefix || 'the bucket'} and nothing else.</p>
      <pre className="check-rule" aria-label="Bucket policy to paste">{source.policy}</pre>
    </div>
  );
}

function ImportProgress({ id }: { id: string }) {
  const pollMs = useAppConfig().pollMs ?? 2000;
  const dataset = useDataset(id, pollMs);
  const status = dataset.data?.status ?? 'COPYING';
  if (status === 'FAILED') return <Banner tone="error" icon="error">The import failed: {dataset.data?.reason ?? 'no reason given'}</Banner>;
  if (status !== 'READY') return <Banner tone="info" icon="schedule">{label(status)}&hellip;</Banner>;
  return <Banner tone="success" icon="check" action={<LinkButton to={`/data/${id}?tab=columns`}>Check the columns</LinkButton>}>The data is ready. Next, check what each column means.</Banner>;
}

function useImport(id: string, version: number | undefined) {
  const api = useApi();
  const pollMs = useAppConfig().pollMs ?? 2000;
  return useQuery({
    queryKey: ['import', id, version],
    enabled: version !== undefined,
    queryFn: async () => readData(await api.GET('/datasets/{id}/imports/{version}', { params: { path: { id, version: version ?? 0 } } })),
    refetchInterval: (q) => (q.state.data?.status === 'LISTING' ? pollMs : false),
  });
}

function Estimate({ imp, onStart, starting }: { imp: Import; onStart: () => void; starting: boolean }) {
  const e = imp.estimate;
  if (imp.status === 'FAILED') return <Banner tone="error" icon="error">The listing failed: {imp.reason ?? 'no reason given'}</Banner>;
  if (!e) return <Banner tone="info" icon="schedule">Listing the source&hellip;</Banner>;
  return (
    <div aria-label="Estimate">
      <p><strong>{count(e.objects)} files, {compact(e.bytes)} bytes, {e.usd < 0.01 ? 'under 0.01 USD' : `about ${money(e.usd)}`}</strong> to copy and keep for 8 days.</p>
      <ul className="plain-list muted">{e.inputs.map((i) => <li key={i}>{i}</li>)}</ul>
      <Button icon="play" onClick={onStart} disabled={starting || imp.status !== 'ESTIMATED'}>Start the copy</Button>
    </div>
  );
}

function ImportSteps({ source }: { source: Source }) {
  const api = useApi();
  const [name, setName] = useState(source.id.replace(/-/g, '_'));
  const create = useMutation({ mutationFn: async () => readData(await api.POST('/datasets/{id}/imports', { params: { path: { id: name } }, body: { source: source.id } })) });
  const imp = useImport(name, create.data?.version);
  const start = useMutation({
    mutationFn: async (i: Import) => readData(await api.POST('/datasets/{id}/imports/{version}/start', { params: { path: { id: i.id, version: i.version } }, body: { estimateId: i.estimate?.id ?? '' } })),
  });
  const submit = (e: FormEvent) => { e.preventDefault(); create.mutate(); };
  return (
    <Card title="Import into CEAP">
      <form onSubmit={submit} aria-label="Import into CEAP">
        <label className="field">Name in CEAP<input value={name} pattern={ID_PATTERN} onChange={(e) => setName(e.target.value)} /></label>
        <Button type="submit" icon="search" disabled={create.isPending || create.isSuccess}>List and estimate</Button>
      </form>
      {create.isError && <ErrorState error={create.error} onRetry={() => create.mutate()} />}
      {imp.data && !start.isSuccess && <Estimate imp={imp.data} starting={start.isPending} onStart={() => imp.data && start.mutate(imp.data)} />}
      {start.isError && <ErrorState error={start.error} />}
      {start.isSuccess && <ImportProgress id={name} />}
    </Card>
  );
}

function SourceCard({ source }: { source: Source }) {
  const api = useApi();
  const [current, setCurrent] = useState(source);
  const check = useMutation({
    mutationFn: async () => readData(await api.POST('/sources/{id}/check', { params: { path: { id: source.id } } })),
    onSuccess: setCurrent,
  });
  return (
    <>
      <Card title={`Source ${current.id}`}>
        <SourcePolicy source={current} />
        <SourceCheck source={current} />
        <Button icon="check" variant="outlined" onClick={() => check.mutate()} disabled={check.isPending}>Check access</Button>
        {check.isError && <ErrorState error={check.error} />}
      </Card>
      {current.check?.ok && <ImportSteps source={current} />}
    </>
  );
}

function useRegister() {
  const api = useApi();
  return useMutation({ mutationFn: async (body: SourceRegistration) => readData(await api.POST('/sources', { body })) });
}

export function AddFromS3() {
  const register = useRegister();
  const [form, setForm] = useState({ id: '', bucket: '', prefix: '', include: '', access: 'open' as 'open' | 'bucket-policy', ownerAccount: '' });
  const set = (k: keyof typeof form) => (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const { ownerAccount, include, ...rest } = form;
    register.mutate({ ...rest, kind: 's3', target: 'ingest', ...(include ? { include } : {}), ...(ownerAccount ? { ownerAccount } : {}) });
  };
  if (register.data) return <SourceCard source={register.data} />;
  return (
    <Card title="An S3 prefix">
      <form onSubmit={submit} aria-label="Register an S3 source">
        <label className="field">Source name<input value={form.id} pattern={ID_PATTERN} onChange={set('id')} required /></label>
        <label className="field">Bucket<input value={form.bucket} onChange={set('bucket')} required /></label>
        <label className="field">Prefix<input value={form.prefix} onChange={set('prefix')} /></label>
        <label className="field">Files to take<input value={form.include} placeholder="*.parquet" onChange={set('include')} /><span className="field-hint">* is any text and ? one character, after the prefix. Empty takes every CSV or Parquet file.</span></label>
        <label className="field">Access<select value={form.access} onChange={set('access')}>
          <option value="open">An open data bucket the stage lists</option>
          <option value="bucket-policy">A company bucket, through its bucket policy</option>
        </select></label>
        {form.access === 'bucket-policy' && <label className="field">Account that owns the bucket<input value={form.ownerAccount} pattern="[0-9]{12}" onChange={set('ownerAccount')} required /></label>}
        <Button type="submit" icon="add" disabled={register.isPending}>Register the source</Button>
      </form>
      {register.isError && <ErrorState error={register.error} />}
    </Card>
  );
}

export function AddFromUrl() {
  const register = useRegister();
  const [id, setId] = useState('');
  const [url, setUrl] = useState('');
  const submit = (e: FormEvent) => { e.preventDefault(); register.mutate({ id, url, kind: 'url', target: 'ingest' }); };
  if (register.data) return <SourceCard source={register.data} />;
  return (
    <Card title="An https URL">
      <form onSubmit={submit} aria-label="Register a URL source">
        <label className="field">Source name<input value={id} pattern={ID_PATTERN} onChange={(e) => setId(e.target.value)} required /></label>
        <label className="field">URL of one .csv, .csv.gz or .parquet file<input type="url" value={url} onChange={(e) => setUrl(e.target.value)} required /></label>
        <Button type="submit" icon="add" disabled={register.isPending}>Register the source</Button>
      </form>
      {register.isError && <ErrorState error={register.error} />}
    </Card>
  );
}
