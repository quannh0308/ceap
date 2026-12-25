import { useQuery } from '@tanstack/react-query';
import { useNavigate, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { BANK_TOUR, readTourReached } from '../components/tour';
import { readData } from '../api/result';
import { useAlarms } from '../api/queries';
import type { components } from '../api/schema';
import { count, money } from '../lib/format';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { TabPanel, Tabs } from '../ui/Tabs';
import { AgentAccess } from './AgentAccess';
import { OpsAgentCard } from './OpsAgentCard';
import { OrgSection } from './org/OrgSection';
import { CapabilityTable } from './work/Capabilities';

const SECTIONS = [
  { id: 'agents', label: 'Agent access' },
  { id: 'operations', label: 'Operations agent' },
  { id: 'organization', label: 'Organization' },
  { id: 'compute', label: 'Compute' },
  { id: 'about', label: 'About' },
];

type QuotaLine = components['schemas']['QuotaLine'];

function BudgetCard({ usd }: { usd?: number }) {
  return (
    <Card title="Compute budget">
      {usd != null
        ? <p>{`The owner set the stage compute budget to ${money(usd)}. Every SageMaker training, Bedrock batch and endpoint task reserves its estimate against it, and a run that would pass what is left is refused before it spends.`}</p>
        : <p>No compute budget is set, so CEAP starts no SageMaker training, Bedrock batch or endpoint task. Glue training runs as before, under its own data jobs budget.</p>}
      <p className="muted">This is an owner setting: the owner sets <code>limits.computeUsd</code> in the stage settings and deploys. CEAP never picks the figure.</p>
    </Card>
  );
}

function QuotaRows({ quotas }: { quotas: QuotaLine[] }) {
  return (
    <table className="stack">
      <caption className="visually-hidden">Service quotas CEAP needs</caption>
      <thead><tr><th scope="col">Quota</th><th scope="col">This account has</th><th scope="col">CEAP needs</th><th scope="col">What to ask for</th></tr></thead>
      <tbody>{quotas.map((q) => (
        <tr key={q.code}><th scope="row">{q.name}</th><td>{count(q.value)}</td><td>{count(q.needed)}</td><td>{q.value < q.needed ? (q.ask ?? `Ask for ${count(q.needed)}`) : 'Enough'}</td></tr>
      ))}</tbody>
    </table>
  );
}

function QuotaCard({ quotas }: { quotas: QuotaLine[] }) {
  const short = quotas.filter((q) => q.value < q.needed);
  return (
    <Card title="Quotas">
      {quotas.length === 0 && <p className="muted">CEAP has not read the quotas yet. It reads them before the first SageMaker or Bedrock batch run.</p>}
      {short.length > 0 && <Banner tone="warning" icon="info">{`${short.length} of ${quotas.length} quotas are below what CEAP needs. Ask for them in Service Quotas; CEAP never asks by itself.`}</Banner>}
      {quotas.length > 0 && <QuotaRows quotas={quotas} />}
    </Card>
  );
}

function ComputeSection() {
  const api = useApi();
  const compute = useQuery({ queryKey: ['settings-compute'], queryFn: async () => readData(await api.GET('/settings/compute')) });
  if (compute.isPending) return <Skeleton lines={2} />;
  if (compute.isError) return <ErrorState error={compute.error} onRetry={() => void compute.refetch()} />;
  return <><BudgetCard usd={compute.data.computeUsd} /><QuotaCard quotas={compute.data.quotas} /></>;
}

function StageAlarms() {
  const alarms = useAlarms().data?.items ?? [];
  if (alarms.length === 0) return null;
  return (
    <Card title={`Stage alarms (${alarms.length})`}>
      <ul className="plain-list">{alarms.map((a) => <li key={a.name}>{a.description}</li>)}</ul>
    </Card>
  );
}

function AboutSection() {
  const api = useApi();
  const config = useAppConfig();
  const health = useQuery({ queryKey: ['health'], queryFn: async () => readData(await api.GET('/health')) });
  if (health.isPending) return <Skeleton lines={2} />;
  if (health.isError) return <ErrorState error={health.error} onRetry={() => void health.refetch()} />;
  return (
    <>
    <StageAlarms />
    <Card title="This CEAP">
      <dl className="facts">
        <div><dt>Stage</dt><dd>{health.data.stage}</dd></div>
        <div><dt>Version</dt><dd><code>{health.data.version}</code></dd></div>
        <div><dt>Service</dt><dd>{health.data.status === 'ok' ? 'Working' : health.data.status}</dd></div>
        {config.demo && <div><dt>Bank tour</dt><dd>Reached step {readTourReached()} of {BANK_TOUR.length} in this browser (counted here only, never sent)</dd></div>}
      </dl>
    </Card>
    <Card title="What CEAP can do">
      <p className="muted">Each step of both loops, and how much of it this version of CEAP has built.</p>
      <CapabilityTable />
    </Card>
    </>
  );
}

export function SettingsPage() {
  const { section = 'agents' } = useParams();
  const navigate = useNavigate();
  const current = SECTIONS.some((s) => s.id === section) ? section : 'agents';
  return (
    <div className="page">
      <PageHeader title="Settings" subtitle="Your organization, agent access, the operations agent, the compute budget and quotas, and this installation. Models moved to Models in the menu." />
      <Tabs label="Settings" tabs={SECTIONS} current={current} onSelect={(id) => navigate(`/settings/${id}`)} />
      <TabPanel id={current}>
        {current === 'organization' && <OrgSection />}
        {current === 'agents' && <AgentAccess />}
        {current === 'operations' && <OpsAgentCard />}
        {current === 'compute' && <ComputeSection />}
        {current === 'about' && <AboutSection />}
      </TabPanel>
    </div>
  );
}
