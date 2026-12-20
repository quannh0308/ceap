import { useQuery } from '@tanstack/react-query';
import { useNavigate, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { BANK_TOUR, readTourReached } from '../components/tour';
import { readData } from '../api/result';
import { useAlarms } from '../api/queries';
import { Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { TabPanel, Tabs } from '../ui/Tabs';
import { AgentAccess } from './AgentAccess';
import { OpsAgentCard } from './OpsAgentCard';
import { OrgSection } from './org/OrgSection';
import { CapabilityTable } from './work/Capabilities';

const SECTIONS = [
  { id: 'agents', label: 'Agent access' },
  { id: 'operations', label: 'Operations agent' },
  { id: 'organization', label: 'Organization' },
  { id: 'about', label: 'About' },
];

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
      <PageHeader title="Settings" subtitle="Your organization, agent access, the operations agent and this installation. Models moved to Models in the menu." />
      <Tabs label="Settings" tabs={SECTIONS} current={current} onSelect={(id) => navigate(`/settings/${id}`)} />
      <TabPanel id={current}>
        {current === 'organization' && <OrgSection />}
        {current === 'agents' && <AgentAccess />}
        {current === 'operations' && <OpsAgentCard />}
        {current === 'about' && <AboutSection />}
      </TabPanel>
    </div>
  );
}
