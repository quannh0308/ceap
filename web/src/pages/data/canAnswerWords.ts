import type { Tone } from '../../ui/Chip';
import type { DataHome } from './homeQueries';

export type DataAnswer = NonNullable<DataHome['answers']>[number];

export const ANSWER_STATES: Record<string, { label: string; tone: Tone }> = {
  can_learn: { label: 'Can learn', tone: 'success' },
  missing: { label: 'Needs more data', tone: 'neutral' },
  refused: { label: 'Cannot test fairly', tone: 'warning' },
};

export function capitalise(text: string): string {
  return text ? text[0].toUpperCase() + text.slice(1) : text;
}

export function answerLink(answer: DataAnswer): string | undefined {
  return answer.state === 'can_learn' && answer.app ? `/apps/${answer.app}` : undefined;
}

export function describePack(id: string): string {
  return capitalise(id.split('@')[0]);
}
