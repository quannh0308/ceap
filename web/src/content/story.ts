import { parse } from 'yaml';
import raw from './story.yaml?raw';

export interface Sourced {
  text: string;
  source: string;
}

export interface Step {
  title: string;
  text: string;
  image: string;
}

export interface Pack {
  id: string;
  title: string;
  question: string;
  needs: string;
  wont: string;
  apps: string[];
  comingSoon?: boolean;
}

export interface Story {
  headline: string;
  where: string;
  steps: Step[];
  proof: Sourced[];
  more: Sourced[];
  for: string[];
  notFor: string[];
  packs: Pack[];
  safe: Sourced[];
}

export const story = parse(raw) as Story;

const repo = 'https://github.com/quannh0308/ceap/blob/main/';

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

export function renderReadmeStory(s: Story): string {
  return [
    `**${s.headline} ${s.where}**`,
    '',
    ...s.steps.map((st, i) => `${i + 1}. **${st.title}:** ${st.text}`),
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
  return m?.[1];
}
