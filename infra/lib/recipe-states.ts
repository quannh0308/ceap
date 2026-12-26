import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { CandidateStates, embedMachineArn, grantEmbedRuns, grantTrainingJobs } from './candidate-states';
import { gateArn, gateState } from './gate-state';
import { TABLE_CATALOG, stateTableName } from './ingest-jobs';
import { JOB_DATABASE_PERMISSIONS, grantDatabase, grantTables } from './lake-grants';
import { personalBucketName } from './personal-grants';
import { readOwnerUnit } from './owner-unit';
import { StageConfig } from './stage-config';

export const RECIPE_FLOWS = ['train', 'score', 'experiment'] as const;
export type RecipeFlow = (typeof RECIPE_FLOWS)[number];
export const RECIPE_TIMEOUT_HOURS = 12;
export const RECIPE_RETRY = { interval: 30, backoff: 4, attempts: 3 };
/** GLUE_RUN_SIZE is what a finished Glue run reports about its size; the gate settles the run's measured cost from it. */
export const GLUE_RUN_SIZE = "{% $states.result.{'DPUSeconds': DPUSeconds, 'ExecutionTime': ExecutionTime, 'MaxCapacity': MaxCapacity, 'ExecutionClass': ExecutionClass, 'Attempt': Attempt} %}";
export const TRANSIENT_ERRORS = ['BlockTransient', 'Glue.ConcurrentRunsExceededException', 'Glue.ThrottlingException', 'Lambda.TooManyRequestsException', 'Lambda.ServiceException'];
export const SLOT_WAIT = { interval: 60, attempts: 60 };
export const RECIPE_METRICS = 'CEAP/Recipes';

export function recipeMachineName(config: StageConfig, flow: RecipeFlow): string {
  return `ceap-${config.stage}-recipe-${flow}`;
}

/** FLOW_ENDS are the Step Functions statuses a recipe flow can end in; each one frees the flow's slot. */
export const FLOW_ENDS = ['SUCCEEDED', 'FAILED', 'TIMED_OUT', 'ABORTED'];

/** glueErrorLogGroup is where the recipe Glue job (role ceap-<stage>-glue-<region>, security configuration ceap-<stage>-glue) writes its error log; the stream is the job run id. */
export function glueErrorLogGroup(config: StageConfig): string {
  return `/aws-glue/jobs/ceap-${config.stage}-glue-role/ceap-${config.stage}-glue-${config.region}/error`;
}

export function recipeExecutionPrefix(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:execution:ceap-${config.stage}-recipe-`;
}

export function recipeMachineArn(config: StageConfig, flow: RecipeFlow): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${recipeMachineName(config, flow)}`;
}

export function blockRunName(config: StageConfig): string {
  return `ceap-${config.stage}-blockrun`;
}

export function armRunName(config: StageConfig): string {
  return `ceap-${config.stage}-recipe-arm`;
}

export function armSecretArn(config: StageConfig): string {
  return `arn:aws:secretsmanager:${config.region}:${config.account}:secret:ceap/${config.stage}/recipe-arms/*`;
}

export const BLOCKRUN_TIMEOUT_SECONDS = 300;
export const BLOCKRUN_MEMORY_MB = 1024;
export const BLOCKRUN_TABLE_PERMISSIONS = ['SELECT', 'DESCRIBE', 'INSERT', 'ALTER'];
export const BLOCKRUN_RESULTS_PREFIX = 'athena/';

export function blockRunWorkgroup(config: StageConfig): string {
  return `ceap-${config.stage}`;
}

export function executorName(config: StageConfig): string {
  return `ceap-${config.stage}-executor`;
}

function lakeBuckets(config: StageConfig): string[] {
  return [`ceap-${config.stage}-tables`, personalBucketName(config)];
}

export interface RecipeStatesProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

const RECORD = { pk: "'RECIPE#' & $input.recipeId", sk: "'RUN#' & $input.flow & '#' & $input.runId" };

export class RecipeStates extends Construct {
  readonly blockRun: lambda.Function;
  readonly armRun: lambda.Function;
  readonly machines: Record<RecipeFlow, sfn.StateMachine>;

  constructor(scope: Construct, id: string, props: RecipeStatesProps) {
    super(scope, id);
    this.blockRun = this.createFunction(props, 'BlockRun', blockRunName(props.config), 'general');
    this.armRun = this.createFunction(props, 'ArmRun', armRunName(props.config), 'arm');
    this.blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'DenyArmSecrets', effect: iam.Effect.DENY, actions: ['secretsmanager:*'], resources: [armSecretArn(props.config)] }));
    this.armRun.addToRolePolicy(new iam.PolicyStatement({ actions: ['secretsmanager:CreateSecret', 'secretsmanager:GetSecretValue', 'secretsmanager:DescribeSecret'], resources: [armSecretArn(props.config)] }));
    this.grantLake(props.config, this.blockRun);
    this.blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'StartTrainFlow', actions: ['states:StartExecution'], resources: [recipeMachineArn(props.config, 'train')] }));
    this.blockRun.addEnvironment('CEAP_RECIPE_TRAIN_MACHINE', recipeMachineArn(props.config, 'train'));
    this.blockRun.addEnvironment('CEAP_GLUE_LOG_GROUP', glueErrorLogGroup(props.config));
    const entries = RECIPE_FLOWS.map((flow) => [flow, this.createMachine(props, flow)] as const);
    this.machines = Object.fromEntries(entries) as Record<RecipeFlow, sfn.StateMachine>;
    this.releaseSlotsOnEnd(props.config);
  }

  private releaseSlotsOnEnd(config: StageConfig): void {
    const prefix = recipeExecutionPrefix(config);
    this.blockRun.addEnvironment('CEAP_RECIPE_EXECUTION_PREFIX', prefix);
    this.blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ReadFlowExecutions', actions: ['states:DescribeExecution'], resources: RECIPE_FLOWS.map((f) => `${prefix}${f}:*`) }));
    new events.Rule(this, 'FlowEnded', {
      ruleName: `ceap-${config.stage}-recipe-flow-ended`,
      eventPattern: { source: ['aws.states'], detailType: ['Step Functions Execution Status Change'],
        detail: { status: FLOW_ENDS, stateMachineArn: RECIPE_FLOWS.map((f) => recipeMachineArn(config, f)) } },
      targets: [new targets.LambdaFunction(this.blockRun, {
        event: events.RuleTargetInput.fromObject({ op: 'release', execution: events.EventField.fromPath('$.detail.name'),
          executionArn: events.EventField.fromPath('$.detail.executionArn'), end: events.EventField.fromPath('$.detail.status') }), retryAttempts: 8 })],
    });
  }

  private grantLake(config: StageConfig, fn: lambda.Function): void {
    const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
    const workgroup = blockRunWorkgroup(config);
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['athena:StartQueryExecution', 'athena:GetQueryExecution', 'athena:GetQueryResults'], resources: [arn('athena', `workgroup/${workgroup}`)] }));
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }));
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [arn('lambda', `function:${executorName(config)}`)] }));
    const kmsAlias = `alias/ceap-${config.stage}-personal`;
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: ['*'], conditions: { 'ForAnyValue:StringEquals': { 'kms:ResourceAliases': [kmsAlias] } } }));
    fn.addEnvironment('CEAP_ATHENA_WORKGROUP', workgroup);
    fn.addEnvironment('CEAP_TABLE_CATALOG', `${TABLE_CATALOG}/${lakeBuckets(config)[0]}`);
    fn.addEnvironment('CEAP_PERSONAL_CATALOG', `${TABLE_CATALOG}/${lakeBuckets(config)[1]}`);
    fn.addEnvironment('CEAP_EXECUTOR_FUNCTION', executorName(config));
    for (const [i, bucket] of lakeBuckets(config).entries()) {
      const bucketArn = arn('s3tables', `bucket/${bucket}`);
      const catalog = `${TABLE_CATALOG}/${bucket}`;
      fn.addToRolePolicy(new iam.PolicyStatement({
        actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace', 's3tables:GetTable', 's3tables:GetTableMetadataLocation', 's3tables:GetTableData', 's3tables:PutTableData', 's3tables:UpdateTableMetadataLocation', 's3tables:CreateTable'],
        resources: [bucketArn, `${bucketArn}/table/*`],
      }));
      fn.addToRolePolicy(new iam.PolicyStatement({
        actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables', 'glue:CreateTable', 'glue:UpdateTable'],
        resources: [arn('glue', 'catalog'), arn('glue', `catalog/${TABLE_CATALOG}`), arn('glue', `catalog/${catalog}`), arn('glue', `database/${catalog}/*`), arn('glue', `table/${catalog}/*`)],
      }));
      const grant = { config, tableBucketName: bucket, database: 'ceap', roleArn: fn.role!.roleArn };
      const db = grantDatabase(this, `BlockRunLakeDb${i}`, { ...grant, permissions: JOB_DATABASE_PERMISSIONS });
      grantTables(this, `BlockRunLakeTables${i}`, { ...grant, permissions: BLOCKRUN_TABLE_PERMISSIONS }).addResourceDependency(db);
    }
  }

  private createFunction(props: RecipeStatesProps, id: string, name: string, role: string): lambda.Function {
    const { config } = props;
    const logGroup = new logs.LogGroup(this, `${id}Logs`, { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const fnRole = new iam.Role(this, `${id}Role`, { roleName: name, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem', 'dynamodb:Query'], resources: [table] }));
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [props.artifacts.arnForObjects('executions/*'), props.artifacts.arnForObjects('recipes/*')] }));
    if (role === 'general') {
      fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject', 's3:GetBucketLocation', 's3:ListBucket'], resources: [props.artifacts.bucketArn, props.artifacts.arnForObjects(`${BLOCKRUN_RESULTS_PREFIX}*`)] }));
      fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['dynamodb:BatchGetItem', 'dynamodb:TransactWriteItems'], resources: [table] }));
    }
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['cloudwatch:PutMetricData'], resources: ['*'], conditions: { StringEquals: { 'cloudwatch:namespace': RECIPE_METRICS } } }));
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['cloudwatch:PutMetricAlarm'], resources: [`arn:aws:cloudwatch:${config.region}:${config.account}:alarm:ceap-${config.stage}-recipe-*`] }));
    props.key.grantEncryptDecrypt(fnRole);
    Validations.of(fnRole).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Run outputs live under executions/ and backups under recipes/; metric data has no resource, so it is scoped by namespace; X-Ray needs *.' });
    return new lambda.Function(this, id, {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role: fnRole,
      memorySize: role === 'general' ? BLOCKRUN_MEMORY_MB : 256,
      timeout: Duration.seconds(role === 'general' ? BLOCKRUN_TIMEOUT_SECONDS : 60),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: { CEAP_STAGE: config.stage, CEAP_TABLE_NAME: stateTableName(config), CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName, CEAP_BLOCKRUN_ROLE: role,
        ...(config.sagemaker?.fixtureTasks ? { CEAP_FIXTURE_TASKS: 'on' } : {}) },
    });
  }

  private createMachine(props: RecipeStatesProps, flow: RecipeFlow): sfn.StateMachine {
    const name = recipeMachineName(props.config, flow);
    const logGroup = new logs.LogGroup(this, `${flow}Logs`, { logGroupName: `/aws/vendedlogs/states/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const machine = new sfn.StateMachine(this, `${flow}Machine`, {
      stateMachineName: name,
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(new FlowStates(this, `${flow}Flow`, props, this.blockRun, this.armRun, flow).chain),
      timeout: Duration.hours(RECIPE_TIMEOUT_HOURS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    machine.addToRolePolicy(new iam.PolicyStatement({ actions: ['glue:StartJobRun', 'glue:GetJobRun', 'glue:GetJobRuns', 'glue:BatchStopJobRun'], resources: [`arn:aws:glue:${props.config.region}:${props.config.account}:job/ceap-${props.config.stage}-*`] }));
    if (flow === 'train') {
      grantTrainingJobs(machine, props.config);
      grantEmbedRuns(machine, props.config);
    }
    props.key.grantEncryptDecrypt(machine);
    Validations.of(machine.role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Block jobs are named per stage, Lambda versions need :*, and X-Ray and log delivery need *.' });
    return machine;
  }
}

class FlowStates extends Construct {
  readonly chain: sfn.IChainable;

  constructor(scope: Construct, id: string, private readonly props: RecipeStatesProps, private readonly blockRun: lambda.IFunction, private readonly armRun: lambda.IFunction,
    private readonly flow: RecipeFlow) {
    super(scope, id);
    this.chain = this.build();
  }

  private invoke(id: string, fn: lambda.IFunction, payload: Record<string, unknown>, assign: Record<string, string>): tasks.LambdaInvoke {
    return tasks.LambdaInvoke.jsonata(this, id, {
      lambdaFunction: fn, payload: sfn.TaskInput.fromObject(payload), outputs: '{% $states.result.Payload %}', retryOnServiceExceptions: true,
      ...(Object.keys(assign).length > 0 ? { assign } : {}),
    });
  }

  private build(): sfn.IChainable {
    const { config } = this.props;
    const init = sfn.Pass.jsonata(this, 'ReadInput', { assign: { input: '{% $states.input %}', exec: '{% $states.context.Execution.Name %}', carry: '{% {} %}', glueRun: '{% {} %}' } });
    const start = this.invoke('Start', this.blockRun, { op: 'start', input: '{% $input %}', execution: '{% $exec %}' },
      { input: '{% $states.result.Payload.input %}', blocks: '{% $states.result.Payload.blocks %}', i: '{% $states.result.Payload.start %}', family: '{% $states.result.Payload.unit %}', carry: '{% $states.result.Payload.carry %}' });
    start.addRetry({ errors: ['SlotsBusy'], interval: Duration.seconds(SLOT_WAIT.interval), maxAttempts: SLOT_WAIT.attempts, backoffRate: 1 });
    const refused = sfn.Fail.jsonata(this, 'Refused', { error: '{% $states.input.Error %}', cause: '{% $states.input.Cause %}' });
    start.addCatch(refused, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const unit = readOwnerUnit(this, 'OwnerUnit', stateTableName(config), `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`, "'DATASET#' & $family");
    const failed = this.failPath();
    const finish = this.invoke('Finish', this.blockRun, { op: 'finish', input: '{% $input %}', execution: '{% $exec %}', state: 'passed', carry: '{% $carry %}' }, {});
    const loop = new sfn.Choice(this, 'NextBlock', { queryLanguage: sfn.QueryLanguage.JSONATA });
    const advance = sfn.Pass.jsonata(this, 'Advance', { assign: { i: '{% $i + 1 %}', glueRun: '{% {} %}' } });
    advance.next(loop);
    const block = this.blockStates(advance, failed);
    loop.when(sfn.Condition.jsonata('{% $i < $count($blocks) %}'), block).otherwise(finish.next(new sfn.Succeed(this, 'Done')));
    return init.next(start).next(unit).next(loop);
  }

  private failPath(): sfn.IChainable {
    const finish = this.invoke('FinishFailed', this.blockRun, { op: 'finish', input: '{% $input %}', execution: '{% $exec %}', state: 'failed', error: '{% $states.input %}' }, {});
    return finish.next(sfn.Fail.jsonata(this, 'Failed', { error: 'RecipeFlowFailed', cause: 'a block failed; its output and its run record say why' }));
  }

  private blockStates(advance: sfn.IChainable, failed: sfn.IChainable): sfn.IChainable {
    const prepare = this.invoke('Prepare', this.blockRun, { op: 'prepare', input: '{% $input %}', block: '{% $blocks[$i] %}', carry: '{% $carry %}', execution: '{% $exec %}' },
      { prep: '{% $states.result.Payload %}', carry: '{% $states.result.Payload.carry %}' });
    prepare.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const after = this.afterRun(advance);
    const { run, glue } = this.runStates(after, failed);
    const gateFn = lambda.Function.fromFunctionArn(this, 'Gate', gateArn(this.props.config));
    const gateInput = { step: '{% $prep.gate.step %}', timeoutMinutes: '{% $prep.gate.minutes %}', usd: '{% $prep.gate.usd %}', record: RECORD };
    const gate = gateState(this, 'Block', gateFn, gateInput);
    const glueGate = gateState(this, 'GlueBlock', gateFn, gateInput);
    for (const g of [gate, glueGate]) g.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    gate.next(run);
    glueGate.next(glue);
    const kind = new sfn.Choice(this, 'BlockKind', { queryLanguage: sfn.QueryLanguage.JSONATA });
    kind.when(sfn.Condition.jsonata("{% $prep.kind = 'carried' %}"), advance);
    if (this.flow === 'train') {
      kind.when(sfn.Condition.jsonata("{% $prep.kind = 'candidates' %}"), new CandidateStates(this, 'Candidates', this.blockRun, gateFn, glueGate, failed, embedMachineArn(this.props.config)).chain);
    }
    kind.when(sfn.Condition.jsonata("{% $prep.kind = 'glue' %}"), glueGate)
      .when(sfn.Condition.jsonata('{% $exists($prep.gate) %}'), gate)
      .otherwise(run);
    return prepare.next(kind);
  }

  private runStates(after: sfn.IChainable, failed: sfn.IChainable): { run: sfn.IChainable; glue: sfn.IChainable } {
    const payload = { op: 'run', input: '{% $input %}', block: '{% $blocks[$i] %}', carry: '{% $carry %}', execution: '{% $exec %}', retryCount: '{% $states.context.State.RetryCount %}' };
    const assign = { res: '{% $states.result.Payload %}', carry: '{% $states.result.Payload.carry %}' };
    const general = this.invoke('RunBlock', this.blockRun, payload, assign);
    const arm = this.invoke('RunArm', this.armRun, payload, assign);
    const glue = new sfn.CustomState(this, 'RunGlue', {
      stateJson: {
        Type: 'Task', Resource: 'arn:aws:states:::glue:startJobRun.sync',
        Arguments: { JobName: '{% $prep.job %}', Arguments: '{% $prep.args %}' },
        Retry: [{ ErrorEquals: TRANSIENT_ERRORS, IntervalSeconds: RECIPE_RETRY.interval, BackoffRate: RECIPE_RETRY.backoff, MaxAttempts: RECIPE_RETRY.attempts }],
        Assign: { glueRun: GLUE_RUN_SIZE },
      },
    });
    const collect = this.invoke('Collect', this.blockRun, { op: 'collect', input: '{% $input %}', block: '{% $blocks[$i] %}', carry: '{% $carry %}', execution: '{% $exec %}' }, assign);
    for (const t of [general, arm, collect]) {
      t.addRetry({ errors: TRANSIENT_ERRORS, interval: Duration.seconds(RECIPE_RETRY.interval), backoffRate: RECIPE_RETRY.backoff, maxAttempts: RECIPE_RETRY.attempts });
      t.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
      t.next(after);
    }
    glue.addCatch(failed, { errors: [sfn.Errors.ALL] });
    glue.next(collect);
    const run = new sfn.Choice(this, 'RunKind', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata("{% $prep.kind = 'arm' %}"), arm)
      .otherwise(general);
    return { run, glue };
  }

  private afterRun(advance: sfn.IChainable): sfn.IChainable {
    const settle = tasks.LambdaInvoke.jsonata(this, 'Settle', {
      lambdaFunction: lambda.Function.fromFunctionArn(this, 'SettleGate', gateArn(this.props.config)),
      payload: sfn.TaskInput.fromObject({ op: 'settle', reservation: '{% $reservation %}', cost: '{% $prep.gate.usd %}', step: '{% $prep.gate.step %}',
        glueRun: "{% $exists($glueRun.ExecutionTime) ? $glueRun : null %}", record: { pk: `{% ${RECORD.pk} %}`, sk: `{% ${RECORD.sk} %}` } }),
      outputs: '{% $states.input %}',
    });
    settle.addRetry({ errors: [sfn.Errors.ALL], interval: Duration.seconds(2), maxAttempts: 3 });
    const park = this.invoke('Park', this.blockRun, { op: 'park', input: '{% $input %}', block: '{% $blocks[$i] %}', carry: '{% $carry %}', execution: '{% $exec %}', state: '{% $res.waiting %}' }, {});
    park.next(new sfn.Succeed(this, 'Parked'));
    const waited = new sfn.Choice(this, 'Waiting', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata("{% $exists($res.waiting) and $res.waiting != '' %}"), park)
      .otherwise(advance);
    settle.addCatch(waited, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    settle.next(waited);
    return new sfn.Choice(this, 'Gated', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata('{% $exists($prep.gate) %}'), settle)
      .otherwise(waited);
  }
}
