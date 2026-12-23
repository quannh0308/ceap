import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as triggers from 'aws-cdk-lib/triggers';
import { Construct } from 'constructs';
import { gateJson } from './gate-state';
import { grantGlueRuns, STATE_SLACK_SECONDS, tableMinutes, tableWorkers } from './glue-run';
import { ingestMachineArn } from './import-workflow';
import { CUBE_READY, FINDER_MODULES, HYPOTHESES_PREFIX, MODEL_RUN_PREFIX, finderJobName } from './ingest-jobs';
import { ROOT_UNIT } from './owner-unit';
import { StageConfig } from './stage-config';

type State = Record<string, unknown>;

/** UNDERSTAND_STATES are the bound states, named as `UnderstandStates` in models/pipeline/flows.go. */
export const UNDERSTAND_STATES = ['PickFinders', 'GateFinders', 'BuildProfiles', 'RunFinders', 'Analyst', 'CheckHypotheses', 'ProposeActions', 'Refresh'];
export const FINDERS = ['forecast', 'segments', 'anomalies', 'changes'];
export const CHECK_CONCURRENCY = 4;
/** FAMILY_PROFILES is the gate step of the profiles run on a family's customer table, such as the telco subscribers. */
export const FAMILY_PROFILES = 'family-profiles';
export const CATCH_UP_HOUR_UTC = 4;
export const MACHINE_HOURS = 6;
const HYPOTHESES_MINUTES = 30;
/** NONE stands for an unset argument, because Glue drops an argument whose value is empty. */
export const NONE = '-';
const orNone = (v: string) => `($exists(${v}) and ${v} != '' ? ${v} : '${NONE}')`;
/** FINDER_ARGS are what a finder reads besides the pick: the change finder the cube plan, the anomaly finder the entity and label. */
const FINDER_ARGS: Record<string, Record<string, string>> = {
  changes: { '--plan': '{% $string($pick.cubePlan) %}' },
  anomalies: { '--entity_column': `{% ${orNone('$pick.entity')} %}`, '--label_column': `{% ${orNone('$pick.label')} %}`, '--label_value': `{% ${orNone('$pick.labelValue')} %}` },
};
const NOVEL_HELD = "$count($verdicts[verdict = 'held' and novel = true])";
/** HYPOTHESES_JUDGE is the run judge novel_held: at least 3 novel ideas held on data the brief did not hold. */
const HYPOTHESES_JUDGE = `{'name': 'novel_held', 'value': ${NOVEL_HELD}, 'bar': 3, 'passed': ${NOVEL_HELD} >= 3}`;

const NOW = '$states.context.State.EnteredTime';
/** TRIGGER is what started a run, for the timeline: the catch-up schedule, a built cube, or a person's model run. */
const TRIGGER = "($catchUp ? 'schedule' : ($cubeRunId != '' ? 'event' : 'person'))";
/** CUBE_CLAIM_PK holds one item per CubeReady a run took, keyed by family, dataset, version and cube run, so a replay starts nothing. */
export const CUBE_CLAIM_PK = `${MODEL_RUN_PREFIX}CUBEREADY`;
const V6 = "$formatNumber($version, '000000')";
const RECORD = { pk: "'DATASET#' & $dataset", sk: `'VERSION#' & ${V6}` };
const OWNER_KEY = "{'pk': {'S': 'DATASET#' & $dataset}, 'sk': {'S': 'OWNER'}}";
const LAMBDA_RETRY = [{ ErrorEquals: ['Lambda.TooManyRequestsException', 'Lambda.ServiceException', 'Lambda.SdkClientException'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3 }];
const GLUE_RETRY = [{ ErrorEquals: ['Glue.ConcurrentRunsExceededException'], IntervalSeconds: 30, BackoffRate: 2, MaxAttempts: 6, JitterStrategy: 'FULL' }];
const CAUSE = '$string($states.errorOutput.Cause)';
const ERROR_TEXT = `$substring(($exists($states.errorOutput.Cause) ? ($contains(${CAUSE}, '"ErrorMessage"') ? $string($parse(${CAUSE}).ErrorMessage) : ${CAUSE}) : $string($states.errorOutput.Error)), 0, 900)`;
const to = (next: string, assign?: Record<string, string>) => [{ ErrorEquals: ['States.ALL'], Next: next, Output: '{% $states.input %}', ...(assign ? { Assign: assign } : {}) }];
const toFailure = () => to('RecordFailure', { failure: `{% ${ERROR_TEXT} %}` });

export function understandMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-understand-with-models`;
}

export function understandMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${understandMachineName(config)}`;
}

export function catchUpName(config: StageConfig): string {
  return `ceap-${config.stage}-catch-up`;
}

/** Fns are the Lambda functions the machine calls; the analyst, checker and actions handlers default to the API. */
export interface UnderstandFns {
  api: string;
  gate: string;
  heavyQuery: string;
  analyst: string;
  checker: string;
  actions: string;
  catchUp: string;
}

export interface UnderstandModelsProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  artifacts: s3.IBucket;
  bus: events.IEventBus;
  gate: lambda.IFunction;
  apiFunctionArn: string;
  heavyQueryArn: string;
  analystArn?: string;
  checkerArn?: string;
  actionsArn?: string;
  catchUpCode: lambda.Code;
  removalPolicy: RemovalPolicy;
}

/**
 * UnderstandModels runs the finders on a version after its cube: CubeReady starts the machine, and the catch-up
 * Lambda starts it daily at 04:00 UTC and once at deploy for story versions whose cube came before the machine.
 */
export class UnderstandModels extends Construct {
  readonly stateMachine: sfn.StateMachine;
  readonly catchUp: lambda.Function;

  constructor(scope: Construct, id: string, props: UnderstandModelsProps) {
    super(scope, id);
    const { config } = props;
    this.catchUp = this.createCatchUp(props);
    const fns: UnderstandFns = {
      api: props.apiFunctionArn, gate: props.gate.functionArn, heavyQuery: props.heavyQueryArn, catchUp: this.catchUp.functionArn,
      analyst: props.analystArn ?? props.apiFunctionArn, checker: props.checkerArn ?? props.apiFunctionArn, actions: props.actionsArn ?? props.apiFunctionArn,
    };
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/vendedlogs/states/${understandMachineName(config)}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: understandMachineName(config),
      definitionBody: sfn.DefinitionBody.fromString(JSON.stringify(buildUnderstandDefinition(config, props, fns))),
      timeout: Duration.hours(MACHINE_HOURS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    this.grantMachine(props, fns);
    new events.Rule(this, 'OnCubeReady', {
      ruleName: `ceap-${config.stage}-cube-ready`, eventBus: props.bus, description: 'Run the finders on a version once its cube is built',
      eventPattern: { source: ['ceap'], detailType: [CUBE_READY] },
      targets: [new targets.SfnStateMachine(this.stateMachine, { retryAttempts: 2 })],
    });
    new events.Rule(this, 'CatchUpDaily', {
      ruleName: `ceap-${config.stage}-catch-up-daily`, description: 'Run the finders on story versions that have no model run yet',
      schedule: events.Schedule.cron({ minute: '0', hour: String(CATCH_UP_HOUR_UTC) }),
      targets: [new targets.LambdaFunction(this.catchUp, { event: events.RuleTargetInput.fromObject({ catchUp: 'daily' }), retryAttempts: 0 })],
    });
    new triggers.Trigger(this, 'CatchUpAtDeploy', { handler: this.catchUp, executeAfter: [this.stateMachine], invocationType: triggers.InvocationType.EVENT });
  }

  private createCatchUp(props: UnderstandModelsProps): lambda.Function {
    const { config } = props;
    const name = catchUpName(config);
    const logGroup = new logs.LogGroup(this, 'CatchUpLogs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'CatchUpRole', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    buildCatchUpStatements(config, props).forEach((st) => role.addToPolicy(st));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The catch-up reads the model run records under MODELRUN#, writes its own log streams, and X-Ray needs *.' });
    return new lambda.Function(this, 'CatchUp', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, handler: 'bootstrap', role,
      code: props.catchUpCode, memorySize: 256, timeout: Duration.minutes(5), logGroup, tracing: lambda.Tracing.ACTIVE,
      environment: {
        CEAP_TABLE_NAME: props.table.tableName, CEAP_API_FUNCTION: props.apiFunctionArn, CEAP_UNDERSTAND_MACHINE: understandMachineArn(config),
        CEAP_INGEST_MACHINE: ingestMachineArn(config), CEAP_DATA_JOBS_USD: String(config.limits.dataJobsUsd),
      },
    });
  }

  private grantMachine(props: UnderstandModelsProps, fns: UnderstandFns): void {
    const { config } = props;
    const role = this.stateMachine.role;
    const invoke = [fns.api, fns.gate, fns.heavyQuery, fns.analyst, fns.checker, fns.actions, fns.catchUp];
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [...new Set(invoke)].flatMap((a) => [a, `${a}:*`]) }));
    grantGlueRuns(role, config, Object.keys(FINDER_MODULES).map((name) => finderJobName(config, name)));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['dynamodb:GetItem'], resources: [props.table.tableArn], conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['DATASET#*'] } } }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['dynamodb:PutItem'], resources: [props.table.tableArn], conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${MODEL_RUN_PREFIX}*`] } } }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects(`${HYPOTHESES_PREFIX}*`)] }));
    props.key.grantEncryptDecrypt(role);
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The machine starts the six finder jobs, writes hypotheses/ objects and MODELRUN# items only, calls its named functions and their versions, and X-Ray and log delivery need *.',
    });
  }
}

/** buildCatchUpStatements let the catch-up list the story versions, read run records and the budget, and start one run. */
export function buildCatchUpStatements(config: StageConfig, props: { table: dynamodb.ITableV2; key: kms.IKey; apiFunctionArn: string }): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [props.apiFunctionArn] }),
    new iam.PolicyStatement({ actions: ['states:ListExecutions'], resources: [understandMachineArn(config), ingestMachineArn(config)] }),
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [understandMachineArn(config)] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:Query', 'dynamodb:GetItem'], resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${MODEL_RUN_PREFIX}*`, `BUDGET#UNIT#${ROOT_UNIT}#*`] } },
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt'], resources: [props.key.keyArn] }),
  ];
}

function invoke(fn: string, payload: string, next: string, extra: State = {}): State {
  return {
    Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke', Arguments: { FunctionName: fn, Payload: payload },
    Output: '{% $states.input %}', Retry: LAMBDA_RETRY, Next: next, ...extra,
  };
}

function putRun(table: dynamodb.ITableV2, finder: string, state: string, reason: string, next?: string): State {
  const body = `$string({'dataset': $dataset, 'version': $version, 'finder': ${finder}, 'runId': $runId, 'rows': 0, 'codeVersion': '', 'at': ${NOW}, 'state': '${state}', 'skip': ${reason}})`;
  return {
    Type: 'Task', Resource: 'arn:aws:states:::dynamodb:putItem',
    Arguments: {
      TableName: table.tableName,
      Item: `{% {'pk': {'S': '${MODEL_RUN_PREFIX}' & $dataset}, 'sk': {'S': 'VERSION#' & ${V6} & '#' & ${finder} & '#' & $runId}, 'at': {'S': ${NOW}}, 'body': {'S': ${body}}} %}`,
    },
    Output: '{% $states.input %}', ...(next ? { Next: next } : { End: true }),
  };
}

function glueRun(config: StageConfig, job: string, rows: string, extraArgs: Record<string, string>, next: string, onFail: string, failAssign?: Record<string, string>): State {
  const [workers, minutes] = [tableWorkers(config, rows), tableMinutes(config, rows)];
  return {
    Type: 'Task', Resource: 'arn:aws:states:::glue:startJobRun.sync',
    Arguments: {
      JobName: finderJobName(config, job),
      Arguments: {
        '--dataset_id': '{% $dataset %}', '--dataset_version': '{% $string($version) %}', '--run_id': '{% $runId %}',
        '--personal_key': "{% $pick.personal ? 'true' : 'false' %}", '--pick': '{% $string($pick) %}', '--unit': '{% $unit %}',
        '--reservation': `{% $reservations[name='${job}'].reservation %}`, '--cost_step': job,
        '--cost_pk': `{% ${RECORD.pk} %}`, '--cost_sk': `{% ${RECORD.sk} %}`, ...extraArgs,
      },
      WorkerType: 'G.1X', NumberOfWorkers: `{% ${workers} %}`, Timeout: `{% ${minutes} %}`,
    },
    TimeoutSeconds: `{% ${minutes} * 60 + ${STATE_SLACK_SECONDS} %}`,
    Retry: GLUE_RETRY, Output: '{% $states.input %}', Catch: to(onFail, failAssign), Next: next,
  };
}

function entryStates(table: dynamodb.ITableV2, artifacts: string, api: string): Record<string, State> {
  return {
    ReadInput: {
      Type: 'Pass',
      Assign: {
        dataset: '{% $states.input.detail.dataset %}', version: '{% $states.input.detail.version %}',
        family: "{% $exists($states.input.detail.family) and $states.input.detail.family != '' ? $states.input.detail.family : $states.input.detail.dataset %}",
        catchUp: '{% $exists($states.input.catchUp) and $states.input.catchUp = true %}', runId: '{% $states.context.Execution.Name %}', artifacts,
        cubeRunId: "{% $exists($states.input.detail.cubeRunId) ? $string($states.input.detail.cubeRunId) : '' %}",
      },
      Next: 'FromCube',
    },
    FromCube: { Type: 'Choice', Choices: [{ Condition: "{% $cubeRunId != '' %}", Next: 'ClaimCube' }], Default: 'ReadOwnerUnit' },
    ClaimCube: {
      Type: 'Task', Resource: 'arn:aws:states:::dynamodb:putItem',
      Arguments: {
        TableName: table.tableName, ConditionExpression: 'attribute_not_exists(pk)',
        Item: `{% {'pk': {'S': '${CUBE_CLAIM_PK}'}, 'sk': {'S': $family & '#' & $dataset & '#' & ${V6} & '#' & $cubeRunId}, 'at': {'S': ${NOW}}, 'execution': {'S': $runId}} %}`,
      },
      Output: '{% $states.input %}',
      Catch: [{ ErrorEquals: ['DynamoDB.ConditionalCheckFailedException'], Next: 'AlreadyRun' }, ...toFailure()],
      Next: 'ReadOwnerUnit',
    },
    AlreadyRun: { Type: 'Succeed', Comment: 'another execution already took this CubeReady: same family, version and cube run' },
    ReadOwnerUnit: {
      Type: 'Task', Resource: 'arn:aws:states:::dynamodb:getItem', Arguments: { TableName: table.tableName, Key: `{% ${OWNER_KEY} %}` },
      Assign: { unit: `{% $exists($states.result.Item.unit) ? $states.result.Item.unit.S : '${ROOT_UNIT}' %}` },
      Output: '{% $states.input %}', Catch: toFailure(), Next: 'PickFinders',
    },
    PickFinders: invoke(api, `{% {'pickFinders': {'id': $dataset, 'version': $version, 'family': $family, 'trigger': ${TRIGGER}}} %}`, 'RecordSkips', {
      Assign: { pick: '{% $states.result.Payload %}' }, Catch: toFailure(),
    }),
    RecordSkips: {
      Type: 'Map', Items: '{% $pick.notRun %}', MaxConcurrency: 4,
      ItemProcessor: { ProcessorConfig: { Mode: 'INLINE' }, StartAt: 'RecordSkip', States: { RecordSkip: putRun(table, '$states.input.finder', 'skipped', '$states.input.reason') } },
      Output: '{% $states.input %}', Catch: to('HasFinders'), Next: 'HasFinders',
    },
    HasFinders: { Type: 'Choice', Choices: [{ Condition: '{% $count($pick.run) > 0 %}', Next: 'GateFinders' }], Default: 'Refresh' },
  };
}

function gateStates(config: StageConfig, table: dynamodb.ITableV2, gate: string): Record<string, State> {
  const family = `$exists($pick.familyProfile) ? [{'name': '${FAMILY_PROFILES}', 'job': 'profiles', 'rows': $pick.familyProfile.rows}] : []`;
  const items = `{% $append($append($pick.profiles ? [{'name': 'profiles', 'rows': $pick.rows}] : [], ${family}), [$pick.run.{'name': 'find-' & $, 'rows': $pick.cells}]) %}`;
  const reserve = gateJson(gate, {
    step: '{% $states.input.name %}', job: `{% 'ceap-${config.stage}-' & ($exists($states.input.job) ? $states.input.job : $states.input.name) %}`,
    workers: `{% ${tableWorkers(config, '$states.input.rows')} %}`, timeoutMinutes: `{% ${tableMinutes(config, '$states.input.rows')} %}`, record: RECORD,
  }, '', '');
  return {
    GateFinders: {
      Type: 'Map', Items: items, MaxConcurrency: 1,
      ItemProcessor: {
        ProcessorConfig: { Mode: 'INLINE' }, StartAt: 'ReserveFinder',
        States: { ReserveFinder: { ...reserve, Assign: undefined, Catch: undefined, Next: undefined, End: true, Output: "{% {'name': $states.input.name, 'reservation': $states.result.Payload.reservation} %}" } },
      },
      Assign: { reservations: '{% $states.result %}' }, Output: '{% $states.input %}',
      Catch: [{ ErrorEquals: ['BudgetRefused'], Next: 'Refused' }, ...toFailure()],
      Next: 'NeedsProfiles',
    },
    Refused: { Type: 'Fail', Error: 'BudgetRefused', Cause: 'the cost check refused the finders of this version; the version record names the limit' },
    NeedsProfiles: { Type: 'Choice', Choices: [{ Condition: '{% $pick.profiles = true %}', Next: 'BuildProfiles' }], Default: 'NeedsFamilyProfiles' },
    RecordProfilesFailed: profileFailure(table, '$failure', 'NeedsFamilyProfiles'),
    BuildProfiles: glueRun(config, 'profiles', '$pick.rows', { '--plan': '{% $string($pick.profilePlan) %}' }, 'NeedsFamilyProfiles', 'RecordProfilesFailed', { failure: `{% ${ERROR_TEXT} %}` }),
    NeedsFamilyProfiles: { Type: 'Choice', Choices: [{ Condition: '{% $exists($pick.familyProfile) %}', Next: 'BuildFamilyProfiles' }], Default: 'RunFinders' },
    RecordFamilyProfilesFailed: profileFailure(table, "'the profiles of ' & $pick.familyProfile.dataset & ': ' & $failure", 'RunFinders'),
    BuildFamilyProfiles: glueRun(config, 'profiles', '$pick.familyProfile.rows', {
      '--dataset_id': '{% $pick.familyProfile.dataset %}', '--dataset_version': '{% $string($pick.familyProfile.version) %}', '--personal_key': 'true',
      '--plan': '{% $string($pick.familyProfile.plan) %}', '--reservation': `{% $reservations[name='${FAMILY_PROFILES}'].reservation %}`, '--cost_step': FAMILY_PROFILES,
    }, 'RunFinders', 'RecordFamilyProfilesFailed', { failure: `{% ${ERROR_TEXT} %}` }),
  };
}

function profileFailure(table: dynamodb.ITableV2, reason: string, next: string): State {
  return { ...putRun(table, "'profiles'", 'failed', reason, next), Catch: to(next) };
}

function finderBranch(config: StageConfig, table: dynamodb.ITableV2, finder: string): State {
  const cap = finder.charAt(0).toUpperCase() + finder.slice(1);
  const done = (state: string) => `{% {'finder': '${finder}', 'state': '${state}'} %}`;
  return {
    StartAt: `Pick${cap}`,
    States: {
      [`Pick${cap}`]: { Type: 'Choice', Choices: [{ Condition: `{% '${finder}' in $pick.run %}`, Next: `Run${cap}` }], Default: `${cap}NotRun` },
      [`Run${cap}`]: glueRun(config, `find-${finder}`, '$pick.cells', FINDER_ARGS[finder] ?? {}, `${cap}Ran`, `Record${cap}Failed`, { finderFailure: `{% ${ERROR_TEXT} %}` }),
      [`${cap}Ran`]: { Type: 'Pass', Output: done('succeeded'), End: true },
      [`Record${cap}Failed`]: { ...putRun(table, `'${finder}'`, 'failed', '$finderFailure', `${cap}Failed`), Catch: to(`${cap}Failed`) },
      [`${cap}Failed`]: { Type: 'Pass', Output: done('failed'), End: true },
      [`${cap}NotRun`]: { Type: 'Pass', Output: done('skipped'), End: true },
    },
  };
}

function finderStates(config: StageConfig, table: dynamodb.ITableV2, fns: UnderstandFns): Record<string, State> {
  const brief = "{'dataset': $dataset, 'version': $version, 'family': $family, 'runId': $runId, 'pick': $pick, 'finders': $finders}";
  return {
    RunFinders: {
      Type: 'Parallel', Branches: FINDERS.map((f) => finderBranch(config, table, f)),
      Assign: { finders: '{% $states.result %}' }, Output: '{% $states.input %}', Next: 'Analyst',
    },
    Analyst: invoke(fns.analyst, `{% {'analyst': ${brief}} %}`, 'HasIdeas', {
      Assign: { analyst: '{% $states.result.Payload %}' }, Catch: to('ProposeActions'),
    }),
    HasIdeas: { Type: 'Choice', Choices: [{ Condition: '{% $exists($analyst.checks) and $count($analyst.checks) > 0 %}', Next: 'CheckHypotheses' }], Default: 'ProposeActions' },
    CheckHypotheses: checkMap(fns),
    ReviewHypotheses: invoke(fns.checker, "{% {'reviewHypotheses': {'family': $family, 'verdicts': $verdicts}} %}", 'WriteHypotheses', {
      Assign: { verdicts: '{% $states.result.Payload %}' }, Output: '{% $states.input %}', Catch: to('WriteHypotheses'),
    }),
    GateHypotheses: {
      ...gateJson(fns.gate, { step: 'hypotheses', job: finderJobName(config, 'hypotheses'), workers: 2, timeoutMinutes: HYPOTHESES_MINUTES, record: RECORD }, 'LoadHypotheses', 'ProposeActions'),
      Assign: { reservations: "{% [{'name': 'hypotheses', 'reservation': $states.result.Payload.reservation}] %}" },
    },
    WriteHypotheses: {
      Type: 'Task', Resource: 'arn:aws:states:::aws-sdk:s3:putObject',
      Arguments: { Bucket: '{% $artifacts %}', Key: `{% '${HYPOTHESES_PREFIX}' & $dataset & '/' & ${V6} & '/' & $runId & '.json' %}`, Body: `{% {'judge': ${HYPOTHESES_JUDGE}, 'items': $verdicts, 'costUsd': $analyst.costUsd} %}` },
      Output: '{% $states.input %}', Catch: to('ProposeActions'), Next: 'GateHypotheses',
    },
    LoadHypotheses: glueRun(config, 'hypotheses', '0', {}, 'ProposeActions', 'ProposeActions'),
    ProposeActions: invoke(fns.actions, `{% {'proposeActions': ${brief}} %}`, 'Refresh', { Catch: to('Refresh') }),
  };
}

function checkMap(fns: UnderstandFns): State {
  const ask = (op: string, result: string) => `{% {'checkHypothesis': {'op': '${op}', 'family': $family, 'dataset': $dataset, 'version': $version, 'runId': $runId, 'item': $states.input${result}}} %}`;
  const judge = (result: string) => ({ ...invoke(fns.checker, ask('verdict', result), '', { Catch: to('CheckFailed') }), Output: '{% $states.result.Payload %}', Next: undefined, End: true });
  return {
    Type: 'Map', Items: '{% $analyst.checks %}', MaxConcurrency: CHECK_CONCURRENCY,
    ItemProcessor: {
      ProcessorConfig: { Mode: 'INLINE' }, StartAt: 'PlanCheck',
      States: {
        PlanCheck: invoke(fns.checker, ask('plan', ''), 'HasQuery', { Assign: { plan: '{% $states.result.Payload %}' }, Catch: to('CheckFailed') }),
        HasQuery: { Type: 'Choice', Choices: [{ Condition: '{% $exists($plan.query) %}', Next: 'RunCheck' }], Default: 'JudgePlan' },
        RunCheck: invoke(fns.heavyQuery, "{% $merge([$plan.query, {'unit': $unit}]) %}", 'JudgeCheck', { Assign: { answer: '{% $states.result.Payload %}' }, Catch: to('CheckFailed') }),
        JudgeCheck: judge(", 'answer': $answer"),
        JudgePlan: judge(''),
        CheckFailed: { Type: 'Pass', Output: "{% $merge([$states.input, {'verdict': 'cannot_check', 'reason': 'the check did not run'}]) %}", End: true },
      },
    },
    Assign: { verdicts: '{% $states.result %}' }, Output: '{% $states.input %}', Catch: to('ProposeActions'), Next: 'ReviewHypotheses',
  };
}

function endStates(table: dynamodb.ITableV2, fns: UnderstandFns): Record<string, State> {
  const next = "{% {'catchUp': 'next', 'after': $states.context.Execution.Id} %}";
  const event = (payload: string, nextState: string) => ({ ...invoke(fns.catchUp, payload, nextState, { Catch: to(nextState) }), Arguments: { FunctionName: fns.catchUp, InvocationType: 'Event', Payload: payload } });
  return {
    Refresh: invoke(fns.api, "{% {'refreshHome': $family, 'after': 'models'} %}", 'RefreshKnowledge', { Catch: to('RefreshKnowledge') }),
    RefreshKnowledge: { ...invoke(fns.api, '', 'PickNext', { Catch: to('PickNext') }), Arguments: { FunctionName: fns.api, InvocationType: 'Event', Payload: "{% {'understandingRefresh': $family} %}" } },
    PickNext: { Type: 'Choice', Choices: [{ Condition: '{% $catchUp %}', Next: 'StartNext' }], Default: 'Understood' },
    StartNext: event(next, 'Understood'),
    Understood: { Type: 'Succeed' },
    RecordFailure: { ...putRun(table, "'machine'", 'failed', "'the model run stopped: ' & $failure", 'PickNextAfterFailure'), Catch: to('PickNextAfterFailure') },
    PickNextAfterFailure: { Type: 'Choice', Choices: [{ Condition: '{% $catchUp %}', Next: 'StartNextAfterFailure' }], Default: 'RunFailed' },
    StartNextAfterFailure: event(next, 'RunFailed'),
    RunFailed: { Type: 'Fail', Error: 'UnderstandFailed', Cause: 'the model run stopped before its finders; the MODELRUN# machine record holds the reason' },
  };
}

/** buildUnderstandDefinition writes the understand-with-models machine in JSONata; every Glue run has its own reservation. */
export function buildUnderstandDefinition(config: StageConfig, props: { table: dynamodb.ITableV2; artifacts: s3.IBucket }, fns: UnderstandFns): State {
  const { table } = props;
  const states = { ...entryStates(table, props.artifacts.bucketName, fns.api), ...gateStates(config, table, fns.gate), ...finderStates(config, table, fns), ...endStates(table, fns) };
  return { QueryLanguage: 'JSONata', StartAt: 'ReadInput', States: JSON.parse(JSON.stringify(states)) };
}
