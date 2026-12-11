import { describeGoal, type GoalSpec } from '../lib/goal';
import { isProblems, yamlToProgram } from '../lib/programYaml';

export function GoalHelp() {
  return (
    <p className="help">
      A goal is a program: one YAML file that says which rows have a gap, which actions may close it, the daily
      budgets, the holdout share and how success is measured. The holdout is a share of gaps CEAP leaves alone on
      purpose, so the results can show what the actions changed.
    </p>
  );
}

export function GoalSentence({ specYaml }: { specYaml: string }) {
  const spec = yamlToProgram(specYaml);
  if (isProblems(spec)) return null;
  return <p role="note" className="card">In plain words: {describeGoal(spec as GoalSpec)}</p>;
}
