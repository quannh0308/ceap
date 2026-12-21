import { parse } from 'yaml';
import raw from './story.yaml?raw';

export interface Sourced {
  text: string;
  source: string;
}

export interface Step {
  title: string;
  text: string;
  short?: string;
  coming?: string;
}

export interface Part {
  text: string;
  coming?: string;
}

export interface Example {
  title: string;
  parts: Part[];
  note: string;
}

export interface Pipelines {
  title: string;
  intro: string;
  coming: string;
  items: Step[];
}

export interface SafeFact extends Sourced {
  short: string;
  icon: string;
}

export interface FigBar {
  label: string;
  value: number;
  text: string;
  tone?: 'warn';
}

export interface StepFigure {
  big: string;
  small: string;
  max?: number;
  bars?: FigBar[];
  limit?: number;
  range?: [number, number, number];
  runs?: FigRun[];
  note?: string;
}

export interface FigRun {
  what: string;
  when: string;
}

export interface HeroStep {
  label: string;
  loop: 0 | 1;
  branch?: string;
  line: string;
  fig: StepFigure;
}

export interface Loop {
  title: string;
  ask: string;
}

export interface Hero {
  source: string;
  dataset: string;
  loops: [Loop, Loop];
  feed: { long: string; short: string };
  steps: HeroStep[];
}

export interface Tile {
  id: 'asks' | 'enrich' | 'scale';
  title: string;
  line: string;
  sources: string[];
  treated?: [number, number];
  control?: [number, number];
  right?: [number, number];
  baseline?: number;
  minutes?: [number, number];
  cost?: number;
}

export interface WelcomeContent {
  headline: string;
  sub: string;
  demoNote: string;
  hero: Hero;
  tiles: Tile[];
}

export interface Pack {
  id: string;
  title: string;
  question: string;
  needs: string;
  wont: string;
  short: string;
  icon: string;
  apps: string[];
  comingSoon?: boolean;
}

export interface Story {
  headline: string;
  where: string;
  steps: Step[];
  example: Example;
  pipelines: Pipelines;
  proof: Sourced[];
  more: Sourced[];
  for: string[];
  notFor: string[];
  packs: Pack[];
  safe: SafeFact[];
  welcome: WelcomeContent;
}

export const story = parse(raw) as Story;

const repo = 'https://github.com/quannh0308/ceap/blob/main/';

export const comingTasks = '.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md';

export function comingLabel(task: string): string {
  return `coming, task ${task}`;
}

function comingMark(task?: string): string {
  return task ? ` *(coming, [task ${task}](${comingTasks}))*` : '';
}

export function sourceUrl(source: string): string {
  return repo + source;
}

function sourcedLines(items: Sourced[]): string[] {
  return items.map((i) => `- ${i.text} ([source](${i.source}))`);
}

function packLine(p: Pack): string {
  const apps = p.comingSoon ? 'coming soon' : p.apps.map((a) => `\`${a}\``).join(', ');
  return `- **${p.title}** (${apps}): ${p.question} Needs: ${p.needs.charAt(0).toLowerCase()}${p.needs.slice(1)} ${p.wont}`;
}

const codeMap = '<!-- map:start --><!-- map:end -->';

function exampleLines({ example, pipelines }: Story): string[] {
  return [
    `### ${example.title}`,
    '',
    example.parts.map((p) => `${p.text}${comingMark(p.coming)}`).join(' '),
    '',
    example.note,
    '',
    `### ${pipelines.title}${comingMark(pipelines.coming)}`,
    '',
    pipelines.intro,
    '',
    ...pipelines.items.map((p) => `- **${p.title}:** ${p.text}${comingMark(p.coming)}`),
    '',
  ];
}

export function renderReadmeStory(s: Story): string {
  return [
    `**${s.headline} ${s.where}**`,
    '',
    ...s.steps.map((st, i) => `${i + 1}. **${st.title}:** ${st.text}${comingMark(st.coming)}`),
    '',
    ...exampleLines(s),
    codeMap,
    '',
    '### Measured on real runs',
    '',
    ...sourcedLines(s.proof),
    ...sourcedLines(s.more),
    '',
    '### Who it is for',
    '',
    ...s.for.map((f) => `- ${f}`),
    '',
    'Not for:',
    '',
    ...s.notFor.map((f) => `- ${f}`),
    '',
    '### Use case packs',
    '',
    ...s.packs.map(packLine),
    '',
    '### Safe by design',
    '',
    ...sourcedLines(s.safe),
  ].join('\n');
}

export function readmeStoryBlock(readme: string): string | undefined {
  const m = /<!-- story:start -->\n([\s\S]*?)\n<!-- story:end -->/.exec(readme);
  return m?.[1].replace(/<!-- map:start -->[\s\S]*?<!-- map:end -->/, codeMap);
}
