import { Duration, Validations } from 'aws-cdk-lib';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { MAX_RESULT_SIZE } from './brain-states';
import { gateArn, gateState, gatedArgs } from './gate-state';
import { grantGlueRuns, sizedRun } from './glue-run';
import { TABLE_CATALOG, stateTableName } from './ingest-jobs';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { apiFunctionArn } from './program-schedules';
import { SLOT_NAMESPACE, StageApp, slotBucketName } from './slot-role';
import { StageConfig } from './stage-config';

export const SLOT_RUN_TIMEOUT_HOURS = 8;
/** The run id the Python side derives from the execution name: lower case, every other character an underscore. */
export const RUN_ID = "$replace($lowercase($states.context.Execution.Name), /[^a-z0-9]/, '_')";

export function slotRunName(config: StageConfig): string {
  return `ceap-${config.stage}-slotrun`;
}

export function slotRunArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${slotRunName(config)}`;
}

export interface SlotStatesProps {
  config: StageConfig;
  key: kms.IKey;
  brainJobName: string;
  slotJobName: string;
  tableBucketArn: string;
  apps: StageApp[];
  appCode: Record<string, string>;
  landingBucket: string;
  artifactsBucket: string;
  /** The lake table bucket, which the probe app tries and must be refused. */
  lakeBucketArn: string;
}

const RECORD = { pk: "'BRAIN#' & $run.dataset", sk: '$run.record' };
/** The stage-wide item one running slot run holds; it expires with the workflow's own timeout. */
export const SLOT_LOCK = { pk: 'SLOTRUN', sk: 'LOCK' };

/**
 * SlotStates is the slot workflow: CEAP writes the slot input, the app runs under the slot role, CEAP checks and
 * judges its output, and the slot input is dropped whether the run passed, failed or was refused.
 */
export class SlotStates extends Construct {
  readonly machine: sfn.StateMachine;
  private readonly slotCatalogId: string;

  constructor(scope: Construct, id: string, props: SlotStatesProps) {
    super(scope, id);
    this.slotCatalogId = `${props.config.account}:${TABLE_CATALOG}/${slotBucketName(props.config)}`;
    const name = slotRunName(props.config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/vendedlogs/states/${name}`, retention: logs.RetentionDays.ONE_MONTH });
    this.machine = new sfn.StateMachine(this, 'Machine', {
      stateMachineName: name,
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(this.build(props)),
      timeout: Duration.hours(SLOT_RUN_TIMEOUT_HOURS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    grantGlueRuns(this.machine.role, props.config, [props.brainJobName, props.slotJobName]);
    props.key.grantEncryptDecrypt(this.machine);
    Validations.of(this.machine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The gate Lambda is invoked by version, the drop lists and deletes the run tables of the slot namespace, and X-Ray and log delivery need *.',
    });
  }

  private build(props: SlotStatesProps): sfn.IChainable {
    const { config } = props;
    const read = sfn.Pass.jsonata(this, 'ReadRun', {
      assign: { run: '{% $states.input %}', rid: `{% ${RUN_ID} %}`, code: `{% ${JSON.stringify(props.appCode)} %}`, entries: `{% ${JSON.stringify(entriesOf(props.apps))} %}` },
    });
    const unit = readOwnerUnit(this, 'SlotUnit', stateTableName(config), tableArn(config), "'DATASET#' & $run.dataset");
    const claim = this.claimLock(config);
    const busy = this.recordBusy(config);
    claim.addCatch(busy, { errors: ['DynamoDB.ConditionalCheckFailedException'], outputs: '{% $states.errorOutput %}' });
    const drop = this.dropInputs(props);
    const failed = this.recordFailure(config, 'SlotFailed').next(drop.start);
    const done = drop.start;
    const judge = this.step(props, 'Judge', 'judge', props.brainJobName, this.brainArgs('slot-judge'), done, failed);
    const app = this.step(props, 'App', 'app', props.slotJobName, this.appArgs(props), judge, failed);
    const input = this.step(props, 'Input', 'input', props.brainJobName, this.brainArgs('slot-input'), app, failed);
    return read.next(claim).next(unit).next(input);
  }

  /** claimLock lets one slot run hold the stage at a time, so the slot role only ever sees one run's tables. */
  private claimLock(config: StageConfig): tasks.CallAwsService {
    return tasks.CallAwsService.jsonata(this, 'ClaimSlot', {
      service: 'dynamodb',
      action: 'putItem',
      iamResources: [tableArn(config)],
      iamAction: 'dynamodb:PutItem',
      parameters: {
        TableName: stateTableName(config),
        Item: {
          pk: { S: SLOT_LOCK.pk }, sk: { S: SLOT_LOCK.sk }, run: { S: '{% $states.context.Execution.Name %}' },
          expiresAt: { N: `{% $string($floor($millis() / 1000) + ${SLOT_RUN_TIMEOUT_HOURS * 3600}) %}` },
        },
        ConditionExpression: 'attribute_not_exists(pk) OR expiresAt < :now',
        ExpressionAttributeValues: { ':now': { N: '{% $string($floor($millis() / 1000)) %}' } },
      },
    });
  }

  private recordBusy(config: StageConfig): sfn.Chain {
    const body = "{% $string({'state': 'refused', 'app': $run.slot.app, 'stage': $run.slot.stage, 'reason': 'another slot run holds the stage; one slot run runs at a time'}) %}";
    const write = tasks.CallAwsService.jsonata(this, 'SlotBusy', {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [tableArn(config)],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: stateTableName(config),
        Key: "{% {'pk': {'S': 'BRAIN#' & $run.dataset}, 'sk': {'S': $run.record}} %}",
        UpdateExpression: 'SET body = :b',
        ExpressionAttributeValues: { ':b': { S: body } },
      },
    });
    return sfn.Chain.start(write).next(new sfn.Succeed(this, 'Busy'));
  }

  private releaseLock(config: StageConfig): tasks.CallAwsService {
    const release = tasks.CallAwsService.jsonata(this, 'ReleaseSlot', {
      service: 'dynamodb',
      action: 'deleteItem',
      iamResources: [tableArn(config)],
      iamAction: 'dynamodb:DeleteItem',
      parameters: {
        TableName: stateTableName(config),
        Key: { pk: { S: SLOT_LOCK.pk }, sk: { S: SLOT_LOCK.sk } },
        ConditionExpression: '#r = :me',
        ExpressionAttributeNames: { '#r': 'run' },
        ExpressionAttributeValues: { ':me': { S: '{% $states.context.Execution.Name %}' } },
      },
    });
    return release;
  }

  private brainArgs(step: string): Record<string, string> {
    return {
      '--step': step, '--spec': '{% $string($run.spec) %}', '--mode': '{% $run.mode %}', '--run': '{% $states.context.Execution.Name %}',
      '--slot': '{% $string($run.slot) %}', '--conf': `spark.driver.maxResultSize=${MAX_RESULT_SIZE}`,
      '--slot_catalog_id': this.slotCatalogId,
    };
  }

  private appArgs(props: SlotStatesProps): Record<string, string> {
    const lake = `${props.config.account}:${TABLE_CATALOG}/ceap-${props.config.stage}-tables`;
    const probe = `{'landing': '${props.landingBucket}', 'artifacts': '${props.artifactsBucket}', 'lakeCatalog': '${lake}', 'lakeBucket': '${props.lakeBucketArn}', 'dataset': $run.dataset, 'ceapTable': 's3tablescatalog.ceap.ds_' & $run.dataset, 'otherTable': 's3tablescatalog.ceap.ds_' & $run.dataset & '__feat_' & $replace($run.name, '-', '_')}`;
    return {
      '--app': '{% $run.slot.app %}', '--stage': '{% $run.slot.stage %}', '--run': '{% $states.context.Execution.Name %}',
      '--app_code': '{% $lookup($code, $run.slot.app) %}', '--entry': "{% $lookup($lookup($entries, $run.slot.app), $run.slot.stage) %}",
      '--mode': '{% $run.mode %}', '--config': '{% $string($run.slot.config) %}', '--probe': `{% $run.slot.app = 'slot-probe' ? $string(${probe}) : '{}' %}`,
    };
  }

  /** step is one gated Glue run, sized by the plan; a refusal or a failure goes to the failure record, then the drop. */
  private step(props: SlotStatesProps, id: string, key: string, job: string, args: Record<string, string>, next: sfn.IChainable, failed: sfn.IChainable): sfn.IChainable {
    const s = `$run.steps.${key}`;
    const gate = gateState(this, id, lambda.Function.fromFunctionArn(this, `${id}Gate`, gateArn(props.config)), {
      step: `slot ${key}`, job, workers: `{% ${s}.workers %}`, workerType: `{% ${s}.workerType %}`, timeoutMinutes: `{% ${s}.minutes %}`, record: RECORD,
    });
    const run = sizedRun(this, `${id}Run`, {
      job, workers: `${s}.workers`, minutes: `${s}.minutes`, workerType: `${s}.workerType`,
      args: { ...args, '--unit': UNIT_ARG, ...gatedArgs(`slot ${key}`, RECORD) },
    });
    gate.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    run.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    gate.next(run).next(next);
    return gate;
  }

  /** recordFailure keeps why the run stopped on its SLOT# card, leaving the costs the gate wrote in place. */
  private recordFailure(config: StageConfig, id: string): tasks.CallAwsService {
    const refused = "$states.input.Error = 'BudgetRefused'";
    const glue = "($c := $exists($states.input.Cause) ? $string($states.input.Cause) : ''; $contains($c, '\"ErrorMessage\"') ? $substring($string($parse($c).ErrorMessage), 0, 400) : $substring($c, 0, 400))";
    const body = `{% $string({'state': ${refused} ? 'refused' : 'error', 'app': $run.slot.app, 'stage': $run.slot.stage, 'reason': 'the slot run stopped: ' & ${glue}}) %}`;
    return tasks.CallAwsService.jsonata(this, id, {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [tableArn(config)],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: stateTableName(config),
        Key: "{% {'pk': {'S': 'BRAIN#' & $run.dataset}, 'sk': {'S': $run.record}} %}",
        UpdateExpression: 'SET body = :b, #at = :t',
        ExpressionAttributeNames: { '#at': 'at' },
        ExpressionAttributeValues: { ':b': { S: body }, ':t': { S: '{% $states.context.State.EnteredTime %}' } },
      },
    });
  }

  /** dropInputs deletes every table of the run in the slot namespace, then refreshes the family home. */
  private dropInputs(props: SlotStatesProps): { start: sfn.IChainable } {
    const { config } = props;
    const list = tasks.CallAwsService.jsonata(this, 'ListRunTables', {
      service: 's3tables',
      action: 'listTables',
      iamResources: [props.tableBucketArn, `${props.tableBucketArn}/table/*`],
      iamAction: 's3tables:ListTables',
      parameters: { TableBucketARN: props.tableBucketArn, Namespace: SLOT_NAMESPACE, Prefix: "{% 'run_' & $rid & '_' %}" },
      outputs: "{% $states.result.Tables ? $states.result.Tables : [] %}",
    });
    const remove = tasks.CallAwsService.jsonata(this, 'DropRunTable', {
      service: 's3tables',
      action: 'deleteTable',
      iamResources: [`${props.tableBucketArn}/table/*`],
      iamAction: 's3tables:DeleteTable',
      parameters: { TableBucketARN: props.tableBucketArn, Namespace: SLOT_NAMESPACE, Name: '{% $states.input.Name %}' },
    });
    remove.addRetry({ errors: ['S3Tables.ConflictException', 'S3Tables.TooManyRequestsException'], interval: Duration.seconds(2), maxAttempts: 3 });
    const each = new sfn.Map(this, 'DropEach', { queryLanguage: sfn.QueryLanguage.JSONATA, items: sfn.ProvideItems.jsonata('{% $states.input %}'), maxConcurrency: 4 });
    each.itemProcessor(remove);
    const refresh = tasks.CallAwsService.jsonata(this, 'SlotRefresh', {
      service: 'lambda',
      action: 'invoke',
      iamResources: [apiFunctionArn(config)],
      iamAction: 'lambda:InvokeFunction',
      parameters: { FunctionName: apiFunctionArn(config), InvocationType: 'Event', Payload: "{% $string({'refreshHome': $run.dataset}) %}" },
    });
    const release = this.releaseLock(config);
    release.addCatch(refresh, { errors: ['DynamoDB.ConditionalCheckFailedException'] });
    list.next(each).next(release).next(refresh).next(new sfn.Succeed(this, 'Dropped'));
    return { start: list };
  }
}

function entriesOf(apps: StageApp[]): Record<string, Record<string, string>> {
  return Object.fromEntries(apps.map((a) => [a.id, a.entries]));
}

function tableArn(config: StageConfig): string {
  return `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
}
