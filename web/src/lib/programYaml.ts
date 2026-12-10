import { parse, stringify } from 'yaml';

export type ProgramForm = Record<string, unknown> & { program: string; dataset: string };

export interface ParseProblem {
  path: string;
  message: string;
}

export function programToYaml(p: ProgramForm): string {
  return stringify(p);
}

export function yamlToProgram(text: string): ProgramForm | ParseProblem[] {
  let value: unknown;
  try {
    value = parse(text);
  } catch (err) {
    return [{ path: 'yaml', message: (err as Error).message.split('\n')[0] }];
  }
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return [{ path: 'yaml', message: 'the program must be a YAML mapping' }];
  }
  const problems = ['program', 'dataset']
    .filter((key) => typeof (value as Record<string, unknown>)[key] !== 'string')
    .map((key) => ({ path: key, message: `${key} must be a string` }));
  return problems.length > 0 ? problems : (value as ProgramForm);
}

export function isProblems(value: ProgramForm | ParseProblem[]): value is ParseProblem[] {
  return Array.isArray(value);
}

export function readBudget(p: ProgramForm): Record<string, number> {
  const arbitration = (p.arbitration ?? {}) as { budget?: Record<string, number> };
  return arbitration.budget ?? {};
}

export function writeBudget(p: ProgramForm, name: string, value: number): ProgramForm {
  const arbitration = (p.arbitration ?? {}) as Record<string, unknown>;
  return { ...p, arbitration: { ...arbitration, budget: { ...readBudget(p), [name]: value } } };
}
