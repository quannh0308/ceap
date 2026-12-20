import { Link, useParams } from 'react-router-dom';
import { programStatus, readSpec, useProgram, useProgramRuns, type Program, type RunSummary } from '../api/queries';
import { usePlanTitle, useProgramTitle } from './programTitle';
import { readableName } from '../lib/words';
import { Chip } from '../ui/Chip';
import { Icon } from '../ui/Icon';
import { ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { OwnerLine } from '../components/OwnerLine';
import { TabPanel, Tabs, useTab, type TabItem } from '../ui/Tabs';
import { CandidatesCard } from './CandidatesCard';
import { CombinedDatasets } from './CombinedDatasets';
import { ModelCard } from './ModelCard';
import { ProgramOverview } from './ProgramOverview';
import { ProgramRuns, readHandOffFormat, readReceiptDays } from './ProgramRuns';
import { ProgramSetup } from './ProgramSetup';

export const STATUS_LABELS = { live: 'Live', replay: 'Practice, no contact column', practice: 'Practice runs only', new: 'Not run yet' };

export function buildTabs(): TabItem[] {
  return [{ id: 'overview', label: 'Overview' }, { id: 'runs', label: 'Runs' }, { id: 'setup', label: 'Setup' }, { id: 'candidates', label: 'Candidates' }];
}

interface ViewProps {
  id: string;
  program: Program;
  runs: RunSummary[];
}

function TabContent({ tab, id, program, runs, title }: ViewProps & { tab: string; title: string }) {
  const spec = usePlanTitle(readSpec(program.specYaml));
  if (tab === 'runs') return <ProgramRuns id={id} runs={runs} title={title} handOff={readHandOffFormat(spec)} receiptDays={readReceiptDays(spec)} />;
  if (tab === 'setup') return <><ProgramSetup program={program} /><CombinedDatasets datasetId={program.datasetId} joins={program.joins} /></>;
  if (tab === 'candidates') {
    const model = spec.rank?.model;
    return <><CandidatesCard programId={id} hasModel={Boolean(model)} />{model && <ModelCard name={model} programId={id} metric={spec.success ?? ''} datasetId={program.datasetId} />}</>;
  }
  return <ProgramOverview id={id} datasetId={program.datasetId} runs={runs} spec={spec} />;
}

function ProgramView({ id, program, runs }: ViewProps) {
  const spec = readSpec(program.specYaml);
  const tabs = buildTabs();
  const [tab, setTab] = useTab(tabs);
  const status = programStatus(runs);
  const title = useProgramTitle(id, spec);
  const ranked = spec.rank?.model ? ', ranked by a model' : '';
  const joined = Object.values(program.joins ?? {}).map(readableName);
  const combined = joined.length > 0 ? ` combined with ${joined.join(' and ')}` : '';
  return (
    <div className="page">
      <Link to="/programs" className="back-link"><Icon name="back" size={18} /> Programs</Link>
      <PageHeader title={title} subtitle={`${readableName(id)}, uses ${readableName(program.datasetId)}${combined}${ranked}`}>
        <div className="chip-row"><Chip tone={status === 'live' ? 'primary' : 'neutral'}>{STATUS_LABELS[status]}</Chip></div>
      </PageHeader>
      <OwnerLine kind="program" id={id} />
      <Tabs label="Program" tabs={tabs} current={tab} onSelect={setTab} />
      <TabPanel id={tab}><TabContent tab={tab} id={id} program={program} runs={runs} title={title} /></TabPanel>
    </div>
  );
}

export function ProgramPage() {
  const { id = '' } = useParams();
  const program = useProgram(id);
  const runs = useProgramRuns(id);
  if (program.isPending || runs.isPending) return <div className="page"><Skeleton /></div>;
  if (program.isError) return <div className="page"><ErrorState error={program.error} onRetry={() => void program.refetch()} /></div>;
  return <ProgramView id={id} program={program.data} runs={runs.data?.items ?? []} />;
}
