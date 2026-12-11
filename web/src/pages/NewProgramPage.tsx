import { useMutation } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useApi } from '../api/context';
import type { ApiClient } from '../api/client';
import { readData } from '../api/result';
import { clearDraft, loadDraft, saveDraft, type Draft } from '../lib/draft';
import { Button } from '../ui/Button';
import { Stepper } from '../ui/Charts';
import { Banner, ErrorState, PageHeader } from '../ui/Surfaces';
import { CheckPlan, ChooseData, ConnectStep, DescribeGoal, PracticeResult, StartStep } from './NewProgramSteps';

export const STEPS = ['Choose data', 'Describe the goal', 'Check the plan', 'Practice run', 'Connect actions', 'Start'];

const INTROS = [
  'Which data should CEAP look after?',
  'Say in one sentence what should be true for every record.',
  'This is what CEAP understood. Nothing runs yet.',
  'A practice run counts what CEAP would do. It changes nothing.',
  'Tell CEAP where it may send questions or changes.',
  'Ready. The first real run waits for an approver before anything is sent.',
];

interface Problem {
  path?: string;
  message: string;
}

async function saveProgram(api: ApiClient, draft: Draft): Promise<string> {
  const result = await api.POST('/programs', { body: { specYaml: draft.specYaml ?? '', gapsSql: draft.gapsSql ?? '' } });
  if (result.data) return result.data.id;
  const body = result.error as { message?: string; details?: Problem[] } | undefined;
  const details = (body?.details ?? []).map((d) => d.message);
  throw new Error([body?.message ?? `save failed with ${result.response.status}`, ...details].join('. '));
}

function useStepActions(draft: Draft, update: (patch: Partial<Draft>) => void) {
  const api = useApi();
  const draftPlan = useMutation({
    mutationFn: async () => readData(await api.POST('/programs/draft', { body: draft.template ? { datasetId: draft.datasetId ?? '', template: draft.template } : { datasetId: draft.datasetId ?? '', goal: draft.goal ?? '' } })),
    onSuccess: (d) => update({ step: 2, specYaml: d.specYaml, gapsSql: d.gapsSql }),
  });
  const save = useMutation({ mutationFn: () => saveProgram(api, draft), onSuccess: (programId) => update({ step: 3, programId }) });
  const practice = useMutation({
    mutationFn: async () => readData(await api.POST('/programs/{id}/preview', { params: { path: { id: draft.programId ?? '' } }, body: {} })),
    onSuccess: (r) => update({ practiceRunId: r.runId }),
  });
  return { draftPlan, save, practice };
}

function canGoOn(draft: Draft): boolean {
  const checks = [Boolean(draft.datasetId), Boolean(draft.template || draft.goal?.trim()), true, Boolean(draft.practiceRunId), true, false];
  return checks[draft.step] ?? false;
}

export function NewProgramPage() {
  const navigate = useNavigate();
  const [draft, setDraft] = useState<Draft>(() => loadDraft());
  const [resumed] = useState(() => draft.step > 0);
  const update = (patch: Partial<Draft>) => setDraft((d) => { const next = { ...d, ...patch }; saveDraft(next); return next; });
  const actions = useStepActions(draft, update);
  const next = () => {
    if (draft.step === 1) actions.draftPlan.mutate();
    else if (draft.step === 2) actions.save.mutate();
    else update({ step: draft.step + 1 });
  };
  const restart = () => { clearDraft(); setDraft({ step: 0 }); };
  const error = actions.draftPlan.error ?? actions.save.error ?? actions.practice.error;
  const busy = actions.draftPlan.isPending || actions.save.isPending;
  return (
    <div className="flow">
      <PageHeader title="New program" subtitle={INTROS[draft.step]} actions={<Button variant="text" onClick={() => navigate('/programs')}>Save and leave</Button>} />
      <Stepper steps={STEPS} current={draft.step} />
      {resumed && <Banner tone="info" icon="info" action={<Button variant="text" onClick={restart}>Start over</Button>}>You are back where you left off.</Banner>}
      <h2>{STEPS[draft.step]}</h2>
      <StepBody draft={draft} update={update} notes={readNotes(actions.draftPlan.data)} onPractice={() => actions.practice.mutate()} practicing={actions.practice.isPending} />
      {error && <ErrorState error={error} />}
      <div className="flow-nav">
        <Button variant="outlined" icon="back" disabled={draft.step === 0} onClick={() => update({ step: draft.step - 1 })}>Back</Button>
        {draft.step < STEPS.length - 1 && <Button onClick={next} disabled={!canGoOn(draft) || busy}>Next</Button>}
      </div>
    </div>
  );
}

interface StepProps {
  draft: Draft;
  update: (p: Partial<Draft>) => void;
  notes: string[];
  onPractice: () => void;
  practicing: boolean;
}

export function readNotes(plan?: { problems: Problem[]; warnings: Problem[] }): string[] {
  return [...(plan?.problems ?? []), ...(plan?.warnings ?? [])].map((p) => p.message);
}

function StepBody({ draft, update, notes, onPractice, practicing }: StepProps) {
  const bodies: ReactNode[] = [
    <ChooseData key="0" draft={draft} update={update} />,
    <DescribeGoal key="1" draft={draft} update={update} />,
    <CheckPlan key="2" draft={draft} problems={notes} />,
    draft.practiceRunId ? <PracticeResult key="3" runId={draft.practiceRunId} /> : <Button key="3" icon="play" onClick={onPractice} disabled={practicing}>Start the practice run</Button>,
    <ConnectStep key="4" draft={draft} />,
    <StartStep key="5" draft={draft} />,
  ];
  return <>{bodies[draft.step]}</>;
}
