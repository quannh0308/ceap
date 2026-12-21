import * as iam from 'aws-cdk-lib/aws-iam';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { busName, stateTableName } from './ingest-jobs';
import { sizedRun, tableMinutes, tableWorkers } from './glue-run';
import { gateArn, gateState, gatedArgs } from './gate-state';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import type { MlStackProps } from './ml-stack';

export const HYPERPARAMETERS = {
  objective: 'binary:logistic', num_round: '200', max_depth: '4', eta: '0.1', eval_metric: 'auc', seed: '7', tree_method: 'exact', base_score: '0.5',
};

type TrainStateProps = MlStackProps;

const TRAIN_DAY_EXPR = '($exists($states.input.run_day) ? $states.input.run_day : $substring($states.context.Execution.StartTime, 0, 10))';
const TRAIN_DAY = `{% ${TRAIN_DAY_EXPR} %}`;
const TARGET_EXPR = "$merge([$exists($states.input.program) ? {'program': $states.input.program} : {}, $exists($states.input.dataset) ? {'dataset': $states.input.dataset} : {}])";
const programExpr = (template: string) => `$exists($states.input.program) ? $states.input.program : ${template}.program`;
const MODEL_PK = "{'S': 'MODEL#' & $model}";
const HYPER_EXPR = `$merge([${JSON.stringify(HYPERPARAMETERS)}, {'scale_pos_weight': $string($manifest.recipe.classWeight.scalePosWeight)}])`;
const modelKey = (file: string) => `'models/' & $model & '/' & $string($version) & '/${file}'`;

export function buildTrainStates(scope: Construct, props: TrainStateProps): sfn.IChainable {
  const programs = Object.fromEntries(props.programs.map((p) => [p.model, p]));
  const template = `$lookup(${JSON.stringify(programs)}, $states.input.model)`;
  const read = sfn.Pass.jsonata(scope, 'ReadModel', {
    assign: {
      model: '{% $states.input.model %}',
      spec: `{% $exists(${template}) ? $merge([${template}, ${TARGET_EXPR}]) : ${template} %}`,
      day: TRAIN_DAY,
      prefix: `{% 'features/' & (${programExpr(template)}) & '/' & ${TRAIN_DAY_EXPR} %}`,
    },
  });
  const champion = readChampion(scope, props);
  const train = gatedGlue(scope, props, 'Train', props.trainJobName, '$manifest.rows', {
    '--prefix': '{% $prefix %}', '--k': '{% $string($spec.budgetPerDay) %}', '--min_gain_at_budget': '{% $string($spec.minGainAtBudget) %}',
    '--model_key': `{% ${modelKey('booster.json')} %}`, '--trees_key': `{% ${modelKey('trees.json')} %}`,
    '--hyperparameters': `{% $string(${HYPER_EXPR}) %}`, '--unit': UNIT_ARG,
  }, { artifact: `{% 's3://${props.artifacts.bucketName}/' & ${modelKey('booster.json')} %}` });
  const unknown = new sfn.Fail(scope, 'UnknownModel', { error: 'model_not_found', cause: 'the model is not declared by any program' });
  const known = sfn.Choice.jsonata(scope, 'IsKnown').when(sfn.Condition.jsonata('{% $exists($spec) %}'), champion).otherwise(unknown);
  const decide = sfn.Choice.jsonata(scope, 'Decide')
    .when(sfn.Condition.jsonata("{% $decision.status = 'champion' %}"), promote(scope, props).next(emitPromoted(scope, props)).next(new sfn.Succeed(scope, 'Promoted')))
    .otherwise(reject(scope, props).next(new sfn.Succeed(scope, 'Rejected')));
  const { own, features } = ownThenFeatures(scope, props);
  champion
    .next(readOwnerUnit(scope, 'ReadOwnerUnit', stateTableName(props.config), tableArn(props), "'PROGRAM#' & $spec.program"))
    .next(nextVersion(scope, props))
    .next(readDatasetRows(scope, props))
    .next(own)
    .next(features)
    .next(readManifest(scope, props))
    .next(checkLabels(scope, props, train));
  train
    .next(readMetrics(scope, props))
    .next(readScores(scope, props))
    .next(decide);
  return read.next(known);
}

function readChampion(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'ReadChampion', {
    service: 'dynamodb',
    action: 'getItem',
    parameters: { TableName: stateTableName(props.config), Key: `{% {'pk': ${MODEL_PK}, 'sk': {'S': 'CHAMPION'}} %}`, ConsistentRead: true },
    iamResources: [tableArn(props)],
    assign: { previous: "{% $exists($states.result.Item) ? $number($states.result.Item.version.N) : 0 %}" },
  });
}

function ownThenFeatures(scope: Construct, props: TrainStateProps): { own: tasks.CallAwsService; features: sfn.Chain } {
  const features = gatedGlue(scope, props, 'Features', props.featuresJobName, '$datasetRows', {
    '--program': '{% $spec.program %}', '--dataset': '{% $spec.dataset %}', '--features_sql': '{% $spec.featuresSql %}', '--label': '{% $spec.label %}',
    '--run_day': '{% $day %}', '--unit': UNIT_ARG,
  });
  const own = ownModel(scope, props);
  own.addCatch(features.startState, { errors: ['DynamoDb.ConditionalCheckFailedException'] });
  return { own, features };
}

function ownModel(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  const item = `{'pk': ${MODEL_PK}, 'sk': {'S': 'OWNER'}, 'org': {'S': 'default'}, 'unit': {'S': $unit}, `
    + "'at': {'S': $states.context.State.EnteredTime}, 'gsi2pk': {'S': 'UNITOBJ#' & $unit}, 'gsi2sk': {'S': 'MODEL#' & $model}}";
  return tasks.CallAwsService.jsonata(scope, 'OwnModel', {
    service: 'dynamodb',
    action: 'putItem',
    parameters: { TableName: stateTableName(props.config), Item: `{% ${item} %}`, ConditionExpression: 'attribute_not_exists(pk)' },
    iamResources: [tableArn(props)],
  });
}

function nextVersion(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'NextVersion', {
    service: 'dynamodb',
    action: 'updateItem',
    parameters: {
      TableName: stateTableName(props.config),
      Key: `{% {'pk': ${MODEL_PK}, 'sk': {'S': 'COUNTER'}} %}`,
      UpdateExpression: 'ADD #n :one',
      ExpressionAttributeNames: { '#n': 'next' },
      ExpressionAttributeValues: { ':one': { N: '1' } },
      ReturnValues: 'UPDATED_NEW',
    },
    iamResources: [tableArn(props)],
    assign: { version: '{% $number($states.result.Attributes.next.N) %}' },
  });
}

// readDatasetRows reads the rows of the dataset's newest version, so the features run is sized like every job that reads a dataset.
function readDatasetRows(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'ReadDatasetRows', {
    service: 'dynamodb',
    action: 'query',
    parameters: {
      TableName: stateTableName(props.config),
      KeyConditionExpression: 'pk = :pk AND begins_with(sk, :v)',
      ExpressionAttributeValues: { ':pk': { S: "{% 'DATASET#' & $spec.dataset %}" }, ':v': { S: 'VERSION#' } },
      ScanIndexForward: false,
      Limit: 1,
    },
    iamResources: [tableArn(props)],
    iamAction: 'dynamodb:Query',
    assign: { datasetRows: '{% $exists($states.result.Items[0].rowCount) ? $number($states.result.Items[0].rowCount.N) : 0 %}' },
  });
}

// gatedGlue reserves the run's largest cost on the program's unit, then runs the job sized from the rows it reads.
function gatedGlue(scope: Construct, props: TrainStateProps, id: string, jobName: string, rows: string, args: Record<string, string>, assign?: Record<string, string>): sfn.Chain {
  const gate = lambda.Function.fromFunctionArn(scope, `${id}GateFunction`, gateArn(props.config));
  const step = id.toLowerCase();
  const rowsOrZero = `($exists(${rows}) ? ${rows} : 0)`;
  const [workers, minutes] = [tableWorkers(props.config, rowsOrZero), tableMinutes(props.config, rowsOrZero)];
  const job = sizedRun(scope, id, { job: jobName, workers, minutes, args: { ...args, ...gatedArgs(step) }, assign });
  return sfn.Chain.start(gateState(scope, id, gate, { step, job: jobName, workers: `{% ${workers} %}`, timeoutMinutes: `{% ${minutes} %}` })).next(job);
}

function readMetrics(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'ReadMetrics', {
    service: 's3',
    action: 'getObject',
    parameters: { Bucket: props.artifacts.bucketName, Key: "{% $prefix & '/model.json' %}" },
    iamResources: [props.artifacts.arnForObjects('features/*')],
    assign: { decision: '{% $parse($states.result.Body) %}' },
  });
}

function checkLabels(scope: Construct, props: TrainStateProps, train: sfn.IChainable): sfn.Choice {
  return sfn.Choice.jsonata(scope, 'Checks')
    .when(sfn.Condition.jsonata("{% $manifest.checks.state = 'passed' %}"), train)
    .otherwise(recordChecks(scope, props).next(new sfn.Succeed(scope, 'FailedChecks')));
}

function readManifest(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'ReadManifest', {
    service: 's3',
    action: 'getObject',
    parameters: { Bucket: props.artifacts.bucketName, Key: "{% $prefix & '/manifest.json' %}" },
    iamResources: [props.artifacts.arnForObjects('features/*')],
    assign: { manifest: '{% $parse($states.result.Body) %}' },
  });
}

function recordChecks(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  const item = `{'pk': ${MODEL_PK}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}, 'version': {'N': $string($version)}, `
    + "'program': {'S': $spec.program}, 'status': {'S': $manifest.checks.state}, 'reason': {'S': $manifest.checks.reason}, "
    + "'trainedAt': {'S': $states.context.State.EnteredTime}, 'recipe': {'S': $string($manifest.recipe)}, 'trust': {'S': $string($manifest.trust)}}";
  return tasks.CallAwsService.jsonata(scope, 'RecordChecks', {
    service: 'dynamodb',
    action: 'putItem',
    parameters: { TableName: stateTableName(props.config), Item: `{% ${item} %}` },
    iamResources: [tableArn(props)],
  });
}

function readScores(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'ReadScores', {
    service: 's3',
    action: 'getObject',
    parameters: { Bucket: props.artifacts.bucketName, Key: "{% $prefix & '/metrics.json' %}" },
    iamResources: [props.artifacts.arnForObjects('features/*')],
    assign: { scores: '{% $parse($states.result.Body) %}' },
  });
}

const SCORE_FIELDS: [string, string][] = [
  ['k', 'k'], ['valueAtBudget', 'value_at_budget'], ['championValue', 'champion_value'],
  ['gainAtBudget', 'gain_at_budget'], ['precisionAtK', 'precision_at_k'], ['auc', 'auc'],
];

function metricsMap(): string {
  const fields = SCORE_FIELDS.map(([name, key]) => `'${name}': {'N': $string($scores.${key} ? $scores.${key} : 0)}`);
  return `{'M': {${fields.join(', ')}}}`;
}

function versionItem(status: string): string {
  return `{'pk': ${MODEL_PK}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}, 'version': {'N': $string($version)}, `
    + `'program': {'S': $spec.program}, 'status': {'S': '${status}'}, 'artifactUri': {'S': $artifact}, `
    + "'trainedAt': {'S': $states.context.State.EnteredTime}, 'reason': {'S': $decision.reason}, "
    + "'recipe': {'S': $decision.recipe}, 'trust': {'S': $decision.trust}, "
    + `'metrics': ${metricsMap()}}`;
}

function candidateItem(status: string): string {
  const id = "$model & '@' & $string($version)";
  const card = "{'M': {'metric': {'S': 'gain_at_budget'}, 'value': {'N': $string($scores.gain_at_budget ? $scores.gain_at_budget : 0)}, "
    + "'rows': {'N': $string($scores.k ? $scores.k : 0)}, 'failed': {'N': '0'}, 'coverage': {'N': '1'}, 'costPerAction': {'N': '0'}, "
    + "'auc': {'N': $string($scores.auc ? $scores.auc : 0)}}}";
  return `{'pk': {'S': 'CANDIDATE#' & $spec.program}, 'sk': {'S': 'model#' & ${id}}, 'program': {'S': $spec.program}, `
    + `'kind': {'S': 'model'}, 'id': {'S': ${id}}, 'status': {'S': '${status}'}, 'reason': {'S': $decision.reason}, `
    + "'evalSet': {'S': $spec.program & '/' & $model & '/time-split'}, 'scoredAt': {'S': $states.context.State.EnteredTime}, "
    + `'scorecard': ${card}}`;
}

function candidateChampion(table: string): string {
  return `{'Put': {'TableName': '${table}', 'Item': {'pk': {'S': 'CANDIDATE#' & $spec.program}, 'sk': {'S': 'CHAMPION#model'}, `
    + "'candidate': {'S': $model & '@' & $string($version)}, 'promotedAt': {'S': $states.context.State.EnteredTime}}}}";
}

function promote(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  const table = stateTableName(props.config);
  const retire = `{'Update': {'TableName': '${table}', 'Key': {'pk': ${MODEL_PK}, 'sk': {'S': 'VERSION#' & $formatNumber($previous, '000000')}}, `
    + "'UpdateExpression': 'SET #s = :r', 'ExpressionAttributeNames': {'#s': 'status'}, 'ExpressionAttributeValues': {':r': {'S': 'retired'}}}}";
  const pointer = `{'Put': {'TableName': '${table}', 'Item': {'pk': ${MODEL_PK}, 'sk': {'S': 'CHAMPION'}, 'version': {'N': $string($version)}, `
    + "'promotedAt': {'S': $states.context.State.EnteredTime}}, 'ConditionExpression': 'attribute_not_exists(recipeCopy)'}}";
  const candidate = `{'Put': {'TableName': '${table}', 'Item': ${candidateItem('champion')}}}`;
  const items = `$append([{'Put': {'TableName': '${table}', 'Item': ${versionItem('champion')}}}, ${pointer}, ${candidate}, ${candidateChampion(table)}], `
    + `$previous > 0 ? [${retire}] : [])`;
  return tasks.CallAwsService.jsonata(scope, 'Promote', {
    service: 'dynamodb',
    action: 'transactWriteItems',
    parameters: { TransactItems: `{% ${items} %}` },
    iamResources: [tableArn(props)],
    additionalIamStatements: [transactItemGrant(props)],
  }).addRetry({ errors: ['DynamoDb.TransactionCanceledException'], maxAttempts: 2 }) as tasks.CallAwsService;
}

function transactItemGrant(props: TrainStateProps): iam.PolicyStatement {
  return new iam.PolicyStatement({ actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:ConditionCheckItem'], resources: [tableArn(props)] });
}

function reject(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  const table = stateTableName(props.config);
  const items = `[{'Put': {'TableName': '${table}', 'Item': ${versionItem('rejected')}}}, {'Put': {'TableName': '${table}', 'Item': ${candidateItem('rejected')}}}]`;
  return tasks.CallAwsService.jsonata(scope, 'Reject', {
    service: 'dynamodb',
    action: 'transactWriteItems',
    parameters: { TransactItems: `{% ${items} %}` },
    iamResources: [tableArn(props)],
    additionalIamStatements: [transactItemGrant(props)],
  });
}

function emitPromoted(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'EmitPromoted', {
    service: 'eventbridge',
    action: 'putEvents',
    iamAction: 'events:PutEvents',
    parameters: {
      Entries: [{
        Source: 'ceap',
        DetailType: 'ModelPromoted',
        EventBusName: busName(props.config),
        Detail: "{% $string({'model': $model, 'program': $spec.program, 'version': $version, 'previousVersion': $previous, 'gainAtBudget': $decision.gainAtBudget}) %}",
      }],
    },
    iamResources: [`arn:aws:events:${props.config.region}:${props.config.account}:event-bus/${busName(props.config)}`],
  });
}

function tableArn(props: TrainStateProps): string {
  return `arn:aws:dynamodb:${props.config.region}:${props.config.account}:table/${stateTableName(props.config)}`;
}
