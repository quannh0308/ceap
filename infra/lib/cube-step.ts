import { Duration } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { gateState, gatedArgs } from './gate-state';
import { sizedRun, tableMinutes, tableWorkers } from './glue-run';
import { CUBE_PREFIX } from './ingest-jobs';
import { UNIT_ARG } from './owner-unit';
import { StageConfig } from './stage-config';

export const CUBE_CLASS = 'FLEX';
export const CUBE_STATES = ['PlanCube', 'GateCube', 'RunCube', 'CubeFailed', 'CubeSkipped'];
const VERSION_RECORD = { pk: "'DATASET#' & $id", sk: "'VERSION#' & $formatNumber($version, '000000')" };
const CAUSE = [
  "($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $glue := $contains($cause, '\"ErrorMessage\"') ? $parse($cause).ErrorMessage : '';",
  " $message := $glue ? $string($glue) : ($states.input.Error & ($cause = '' ? '' : ': ' & $cause));",
  ' $substring($message, 0, 900))',
].join('');

export interface CubeStepProps {
  config: StageConfig;
  table: dynamodb.ITableV2;
  gate: lambda.IFunction;
  apiFunctionArn: string;
  job: string;
}

/**
 * cubeStep runs as the ingest role's job, the one role that may read personal tables; the plan makes no personal
 * column a dimension. It plans the cube in the API, then runs the gated cube job on the version. Any failure records the cube as
 * not built with its reason on the CUBE# item and goes on: the ingest never fails for its story.
 */
export function cubeStep(scope: Construct, props: CubeStepProps, next: sfn.IChainable): sfn.IChainable {
  const rows = '$summary.rowCount';
  const [workers, minutes] = [tableWorkers(props.config, rows), tableMinutes(props.config, rows)];
  const failed = recordCube(scope, 'CubeFailed', props, 'failed', CAUSE);
  failed.next(next);
  const skipped = recordCube(scope, 'CubeSkipped', props, 'skipped', '$cubePlan.skip');
  skipped.next(next);
  const api = lambda.Function.fromFunctionAttributes(scope, 'CubeApi', { functionArn: props.apiFunctionArn, sameEnvironment: true });
  const plan = tasks.LambdaInvoke.jsonata(scope, 'PlanCube', {
    lambdaFunction: api,
    payload: sfn.TaskInput.fromObject({ cubePlan: { id: '{% $id %}', version: '{% $version %}' } }),
    taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
    assign: { cubePlan: '{% $states.result.Payload %}' },
    outputs: '{% $states.input %}',
  });
  plan.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
  const run = sizedRun(scope, 'RunCube', { job: props.job, workers, minutes, executionClass: `'${CUBE_CLASS}'`,
    args: { '--plan': '{% $string($cubePlan.plan) %}', '--unit': UNIT_ARG, ...gatedArgs('cube', VERSION_RECORD) } });
  run.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
  run.next(next);
  const gate = gateState(scope, 'Cube', props.gate, { step: 'cube', job: props.job, workers: `{% ${workers} %}`, executionClass: CUBE_CLASS, timeoutMinutes: `{% ${minutes} %}`, record: VERSION_RECORD });
  gate.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
  gate.next(run);
  plan.next(sfn.Choice.jsonata(scope, 'HasCubePlan')
    .when(sfn.Condition.jsonata('{% $exists($cubePlan.plan) %}'), gate)
    .otherwise(skipped));
  return plan;
}

function recordCube(scope: Construct, id: string, props: CubeStepProps, status: string, reason: string): tasks.CallAwsService {
  const body = `$string({'status': '${status}', 'reason': ${reason}, 'version': $version, 'at': $states.context.State.EnteredTime})`;
  const item = [
    `{% {'pk': {'S': '${CUBE_PREFIX}' & $id}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')},`,
    ` 'status': {'S': '${status}'}, 'at': {'S': $states.context.State.EnteredTime}, 'body': {'S': ${body}}} %}`,
  ].join('');
  return tasks.CallAwsService.jsonata(scope, id, {
    service: 'dynamodb',
    action: 'putItem',
    iamResources: [props.table.tableArn],
    iamAction: 'dynamodb:PutItem',
    parameters: { TableName: props.table.tableName, Item: item },
    outputs: '{% $states.input %}',
  });
}
