import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { BANK_TOUR, readTourReached } from '../components/tour';
import { readSpec, useProgramIds, usePrograms } from '../api/queries';
import { readData } from '../api/result';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { TabPanel, Tabs } from '../ui/Tabs';
import { AgentAccess } from './AgentAccess';
import { ModelCard } from './ModelCard';
import { OpsAgentCard } from './OpsAgentCard';

const SECTIONS = [
  { id: 'models', label: 'Models' },
  { id: 'agents', label: 'Agent access' },
  { id: 'operations', label: 'Operations agent' },
  { id: 'about', label: 'About' },
];

function ModelsSection() {
  const { loading, ids } = useProgramIds();
  const programs = usePrograms(ids);
  if (loading || programs.some((p) => p.isPending)) return <Skeleton />;
  const models = programs.flatMap((p) => {
    const spec = readSpec(p.data?.specYaml);
    return p.data && spec.rank?.model ? [{ name: spec.rank.model, programId: p.data.id, metric: spec.success ?? '', datasetId: p.data.datasetId }] : [];
  });
  const intro = (
    <p className="muted">
      These are program models: each ranks the records of one program. The models CEAP learns from a dataset's own outcomes are on that dataset's{' '}
      What CEAP learned page, under <Link to="/data">Data</Link>.
    </p>
  );
  if (models.length === 0) return <>{intro}<EmptyState title="No program models yet" text="A program can rank its records with a model. None does yet." /></>;
  return <>{intro}{models.map((m) => <ModelCard key={m.name} {...m} />)}</>;
}

function AboutSection() {
  const api = useApi();
  const config = useAppConfig();
  const health = useQuery({ queryKey: ['health'], queryFn: async () => readData(await api.GET('/health')) });
  if (health.isPending) return <Skeleton lines={2} />;
  if (health.isError) return <ErrorState error={health.error} onRetry={() => void health.refetch()} />;
  return (
    <Card title="This CEAP">
      <dl className="facts">
        <div><dt>Stage</dt><dd>{health.data.stage}</dd></div>
        <div><dt>Version</dt><dd><code>{health.data.version}</code></dd></div>
        <div><dt>Service</dt><dd>{health.data.status === 'ok' ? 'Working' : health.data.status}</dd></div>
        {config.demo && <div><dt>Bank tour</dt><dd>Reached step {readTourReached()} of {BANK_TOUR.length} in this browser (counted here only, never sent)</dd></div>}
      </dl>
    </Card>
  );
}

export function SettingsPage() {
  const { section = 'models' } = useParams();
  const navigate = useNavigate();
  const current = SECTIONS.some((s) => s.id === section) ? section : 'models';
  return (
    <div className="page">
      <PageHeader title="Settings" subtitle="Models, agent access, the operations agent and this installation." />
      <Tabs label="Settings" tabs={SECTIONS} current={current} onSelect={(id) => navigate(`/settings/${id}`)} />
      <TabPanel id={current}>
        {current === 'models' && <ModelsSection />}
        {current === 'agents' && <AgentAccess />}
        {current === 'operations' && <OpsAgentCard />}
        {current === 'about' && <AboutSection />}
      </TabPanel>
    </div>
  );
}
