import type { Flow, FlowStep } from './queries';
import { flowAnchor, stepState } from './flowWords';
import { funnelStageOf, groupTone, groupsOf, type StepGroup } from './flowView';

export type Diagram = NonNullable<Flow['diagram']>;
export type DiagramNode = Diagram['nodes'][number];
export type DiagramEdge = Diagram['edges'][number];

/** SERVICE_NAMES name each icon kind the diagram draws by its AWS service, for labels and the text alternative. */
export const SERVICE_NAMES: Record<string, string> = {
  lambda: 'AWS Lambda', glue: 'AWS Glue', s3: 'Amazon S3', ddb: 'Amazon DynamoDB', athena: 'Amazon Athena', sfn: 'AWS Step Functions',
  sns: 'Amazon SNS', sqs: 'Amazon SQS', eventbridge: 'Amazon EventBridge', scheduler: 'EventBridge Scheduler', bedrock: 'Amazon Bedrock',
  s3tables: 'Amazon S3 Tables', s3vectors: 'Amazon S3 Vectors', apigw: 'Amazon API Gateway', secrets: 'AWS Secrets Manager',
  cloudwatch: 'Amazon CloudWatch', firehose: 'Amazon Data Firehose', ses: 'Amazon SES', sagemaker: 'Amazon SageMaker AI',
};

/** PROPOSED_WORDS say why a step is drawn proposed, by the detail the server gives it. */
const PROPOSED_WORDS: Record<string, string> = {
  'not run': 'proposed: the newest run did not reach it',
  'ran, not recorded': 'it ran, but its run record names nothing that ran it',
};

export function serviceName(kind?: string): string {
  return (kind && SERVICE_NAMES[kind]) || kind || 'not recorded';
}

/** stageAnchor is the page id of one stage card of a flow, so the stage diagram can scroll to it. */
export function stageAnchor(flowId: string, index: number): string {
  return `${flowAnchor(flowId)}-stage-${index}`;
}

const SIGNED = /[+-−]?\d[\d,]*(?:\.\d+)?\s?(?:%|percentage points?)/;

/** stepOutcome is one step's result in a few words for the stage diagram: its count, else its honest tick or verdict
 * with the first measured change its own line states. */
export function stepOutcome(s: FlowStep): string {
  const stage = funnelStageOf(s);
  if (stage) return `${stage.count.toLocaleString('en-US')} ${stage.label}`;
  const label = stepState(s).label;
  const change = s.block === 'measure' && s.text ? SIGNED.exec(s.text)?.[0] : undefined;
  return change ? `${label}: ${change}` : label;
}

export interface Stage { group: StepGroup; tone: string; lines: { name: string; outcome: string }[] }

/** stagesOf are a flow's stages for the stage diagram: each stage with its worst state and one outcome per step that
 * says something new, so steps that keep the count and only pass along fold away. */
export function stagesOf(f: Flow): Stage[] {
  return groupsOf(f).map((g) => {
    const lines: Stage['lines'] = [];
    for (const s of g.steps) {
      const outcome = stepOutcome(s);
      const last = lines[lines.length - 1];
      if (last && last.outcome === outcome) continue;
      if (s.state === 'done' && outcome === 'Done' && g.steps.length > 1) continue;
      lines.push({ name: s.name, outcome });
    }
    if (lines.length === 0) lines.push({ name: g.title, outcome: stepState(g.steps[g.steps.length - 1]).label });
    return { group: g, tone: groupTone(g), lines };
  });
}

export interface ArchColumns { compute: DiagramNode[]; steps: DiagramNode[]; data: DiagramNode[] }

/** columnsOf lays a diagram out the way an AWS diagram reads: what runs the steps on the left, the state machine's
 * steps in order in the middle, and the resources the steps read and write on the right. */
export function columnsOf(d: Diagram): ArchColumns {
  const steps = d.nodes.filter((n) => n.role === 'step').sort((a, b) => (a.step ?? 0) - (b.step ?? 0));
  const order = new Map(steps.map((n, i) => [n.id, i]));
  const firstStep = (n: DiagramNode) => Math.min(...d.edges.filter((e) => e.from === n.id || e.to === n.id)
    .map((e) => order.get(e.from === n.id ? e.to : e.from) ?? 99));
  const byFirst = (a: DiagramNode, b: DiagramNode) => firstStep(a) - firstStep(b) || a.name.localeCompare(b.name);
  return { compute: d.nodes.filter((n) => n.role === 'compute').sort(byFirst), steps, data: d.nodes.filter((n) => n.role === 'data').sort(byFirst) };
}

/** touchedBy says which steps read and which wrote a resource node, or which steps a function runs, by step number in
 * flow order, so a stacked diagram with no arrows still reads. */
export function touchedBy(d: Diagram, n: DiagramNode): string | undefined {
  const order = new Map(d.nodes.filter((x) => x.role === 'step').map((x) => [x.id, (x.step ?? 0) + 1]));
  const steps = (verb: string, from: boolean) => d.edges.filter((e) => e.verb === verb && (from ? e.from === n.id : e.to === n.id))
    .map((e) => order.get(from ? e.to : e.from)).filter((x): x is number => x !== undefined).sort((a, b) => a - b);
  const words = (label: string, list: number[]) => (list.length ? `${label} ${list.length === 1 ? 'step' : 'steps'} ${list.join(', ')}` : '');
  const parts = n.role === 'compute' ? [words('runs', steps('runs', true))] : [words('read by', steps('reads', true)), words('written by', steps('writes', false))];
  return parts.filter(Boolean).join('; ') || undefined;
}

/** describeDiagram is the text alternative of a flow's architecture: what runs which steps, and what each step reads
 * and writes, by the names the run record gives. */
export function describeDiagram(d: Diagram): string[] {
  const byId = new Map(d.nodes.map((n) => [n.id, n]));
  const machine = d.machine ? [`${serviceName('sfn')} state machine ${d.machine}${d.machineState === 'proposed' ? ', proposed: it has not run' : ''}.`] : [];
  const compute = d.nodes.filter((n) => n.role === 'compute').map((c) => computeWords(d, byId, c));
  const steps = d.nodes.filter((n) => n.role === 'step').map((s) => stepWords(d, byId, s));
  return [...machine, ...compute, ...steps];
}

function computeWords(d: Diagram, byId: Map<string, DiagramNode>, c: DiagramNode): string {
  const steps = d.edges.filter((e) => e.from === c.id && e.verb === 'runs').map((e) => byId.get(e.to)?.name ?? e.to);
  return `${serviceName(c.service)} ${c.name} runs ${steps.length} ${steps.length === 1 ? 'step' : 'steps'}: ${steps.join(', ')}.`;
}

function namesOf(nodes: (DiagramNode | undefined)[]): string {
  return nodes.flatMap((n) => (n ? [`${serviceName(n.service)} ${n.name}`] : [])).join(', ');
}

function stepWords(d: Diagram, byId: Map<string, DiagramNode>, s: DiagramNode): string {
  const reads = namesOf(d.edges.filter((e) => e.to === s.id && e.verb === 'reads').map((e) => byId.get(e.from)));
  const writes = namesOf(d.edges.filter((e) => e.from === s.id && e.verb === 'writes').map((e) => byId.get(e.to)));
  const parts = [reads && `reads ${reads}`, writes && `writes ${writes}`].filter(Boolean);
  const state = s.state === 'proposed' ? ` (${PROPOSED_WORDS[s.detail ?? ''] ?? 'proposed: no run record names what ran it'})` : '';
  return `${s.name}${state}${parts.length ? `: ${parts.join('; ')}` : ''}.`;
}
