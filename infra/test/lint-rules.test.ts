import * as path from 'path';
import { spawnSync } from 'child_process';

const root = path.join(__dirname, '..');
const eslintBin = path.join(path.dirname(require.resolve('eslint')), '..', 'bin', 'eslint.js');

interface LintResult {
  messages: { ruleId: string | null }[];
}

function lintCase(rule: string): string[] {
  const file = path.join(__dirname, 'lint-cases', `${rule}.ts`);
  const run = spawnSync(process.execPath, [eslintBin, '--no-ignore', '--format', 'json', file], {
    cwd: root,
    encoding: 'utf8',
  });
  const results = JSON.parse(run.stdout) as LintResult[];
  return results.flatMap((r) => r.messages.map((m) => m.ruleId ?? ''));
}

test.each(['max-depth', 'max-lines-per-function', 'complexity'])('eslint rule %s trips', (rule) => {
  expect(lintCase(rule)).toContain(rule);
});
