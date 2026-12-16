import * as fs from 'fs';
import * as path from 'path';
import type { RankedProgram } from './ml-stack';

export const APPS_DIR = path.join(__dirname, '..', '..', 'apps');
export const DEFAULT_MIN_GAIN_AT_BUDGET = 0.02;
export const DEFAULT_BUDGET = 20;

export function readTopLevel(lines: string[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of lines) {
    const m = /^([a-z_]+):\s*(\S.*)?$/.exec(line);
    if (m) out[m[1]] = (m[2] ?? '').trim();
  }
  return out;
}

export function readBlock(lines: string[], name: string): Record<string, string> | undefined {
  const start = lines.indexOf(`${name}:`);
  if (start < 0) return undefined;
  const out: Record<string, string> = {};
  for (const line of lines.slice(start + 1)) {
    const m = /^ {2}([a-z_]+):\s*(\S.*)$/.exec(line);
    if (!m) break;
    out[m[1]] = m[2].trim();
  }
  return out;
}

export function readRankedProgram(dir: string): RankedProgram | undefined {
  const lines = fs.readFileSync(path.join(dir, 'program.yaml'), 'utf8').split('\n');
  const top = readTopLevel(lines);
  const rank = readBlock(lines, 'rank');
  if (!rank?.model) return undefined;
  const sql = rank.features ? fs.readFileSync(path.join(dir, rank.features), 'utf8') : '';
  return {
    program: top.program,
    model: rank.model,
    dataset: top.dataset,
    featuresSql: sql.replaceAll('{{subject}}', top.subject),
    label: rank.label ?? '',
    budgetPerDay: Number(rank.budget_per_day ?? DEFAULT_BUDGET),
    minGainAtBudget: Number(rank.min_gain_at_budget ?? DEFAULT_MIN_GAIN_AT_BUDGET),
    serving: rank.serving ?? 'batch',
  };
}

export function listRankedPrograms(root = APPS_DIR): RankedProgram[] {
  return fs.readdirSync(root, { withFileTypes: true })
    .filter((d) => d.isDirectory() && fs.existsSync(path.join(root, d.name, 'template', 'program.yaml')))
    .map((d) => readRankedProgram(path.join(root, d.name, 'template')))
    .filter((p): p is RankedProgram => p !== undefined);
}
