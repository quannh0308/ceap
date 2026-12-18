import * as iam from 'aws-cdk-lib/aws-iam';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const MIN_RUN_MINUTES = 30;
export const START_HOURS = 0.1;
export const STATE_SLACK_SECONDS = 600;

export interface SizedRunProps {
  job: string;
  /** JSONata expression (without braces) for the workers. */
  workers: string;
  /** JSONata expression (without braces) for the run's Timeout in minutes. */
  minutes: string;
  args: Record<string, string>;
  assign?: Record<string, string>;
  /** JSONata expression (without braces) for the worker type; G.1X when absent. */
  workerType?: string;
  /** JSONata expression (without braces) for the execution class, such as FLEX; STANDARD when absent. */
  executionClass?: string;
}

/**
 * sizedRun starts a Glue job with the workers and Timeout its estimate gives, and waits for it. The state stops 10
 * minutes after the run's own Timeout, so Glue ends a slow run first and the state names it.
 */
export function sizedRun(scope: Construct, id: string, props: SizedRunProps): sfn.CustomState {
  return new sfn.CustomState(scope, id, {
    stateJson: {
      Type: 'Task',
      Resource: 'arn:aws:states:::glue:startJobRun.sync',
      Arguments: {
        JobName: props.job,
        Arguments: props.args,
        WorkerType: props.workerType ? `{% ${props.workerType} %}` : 'G.1X',
        ...(props.executionClass ? { ExecutionClass: `{% ${props.executionClass} %}` } : {}),
        NumberOfWorkers: `{% ${props.workers} %}`,
        Timeout: `{% ${props.minutes} %}`,
      },
      TimeoutSeconds: `{% ${props.minutes} * 60 + ${STATE_SLACK_SECONDS} %}`,
      ...(props.assign ? { Assign: props.assign } : {}),
    },
  });
}

/** tableWorkers sizes a job that reads rows of a dataset table, as the estimate does: clamp(ceil(rows / per-worker), 2, max). */
export function tableWorkers(config: StageConfig, rows: string): string {
  const { maxWorkers, tableRowsPerWorkerSecond, targetHours } = config.glue;
  const perWorker = tableRowsPerWorkerSecond * targetHours * 3600;
  return `$max([2, $min([${Math.max(maxWorkers, 2)}, $ceil(${rows} / ${perWorker})])])`;
}

/** tableMinutes is twice the estimated hours of that job in minutes, at least 30. */
export function tableMinutes(config: StageConfig, rows: string): string {
  const rate = config.glue.tableRowsPerWorkerSecond;
  const hours = `(${rows} / (${tableWorkers(config, rows)} * ${rate} * 3600) + ${START_HOURS})`;
  return `$max([${MIN_RUN_MINUTES}, $ceil(${hours} * 120)])`;
}

/** grantGlueRuns lets a state machine start, watch and stop the named jobs, as the CDK Glue task would. */
export function grantGlueRuns(role: iam.IRole, config: StageConfig, jobs: string[]): void {
  role.addToPrincipalPolicy(new iam.PolicyStatement({
    actions: ['glue:StartJobRun', 'glue:GetJobRun', 'glue:GetJobRuns', 'glue:BatchStopJobRun'],
    resources: jobs.map((job) => `arn:aws:glue:${config.region}:${config.account}:job/${job}`),
  }));
}
