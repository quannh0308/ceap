import { Duration } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { busName, stateTableName } from './ingest-jobs';
import type { MlStackProps } from './ml-stack';

export const XGBOOST_ACCOUNTS: Record<string, string> = {
  'us-east-1': '683313688378',
  'us-west-2': '246618743249',
  'eu-west-1': '141502667606',
  'eu-central-1': '492215442770',
};
export const XGBOOST_TAG = 'sagemaker-xgboost:1.7-1';
export const HYPERPARAMETERS = { objective: 'binary:logistic', num_round: '200', max_depth: '4', eta: '0.1', eval_metric: 'auc', seed: '7' };

interface TrainStateProps extends MlStackProps {
  sagemakerRole: iam.IRole;
}

const TRAIN_DAY_EXPR = '($exists($states.input.run_day) ? $states.input.run_day : $substring($states.context.Execution.StartTime, 0, 10))';
const TRAIN_DAY = `{% ${TRAIN_DAY_EXPR} %}`;
const TARGET_EXPR = "$merge([$exists($states.input.program) ? {'program': $states.input.program} : {}, $exists($states.input.dataset) ? {'dataset': $states.input.dataset} : {}])";
const programExpr = (template: string) => `$exists($states.input.program) ? $states.input.program : ${template}.program`;
const MODEL_PK = "{'S': 'MODEL#' & $model}";
const HYPER_EXPR = `$merge([${JSON.stringify(HYPERPARAMETERS)}, {'scale_pos_weight': $string($manifest.recipe.classWeight.scalePosWeight)}])`;
const s3Uri = (bucket: s3.IBucket, key: string) => `{% 's3://${bucket.bucketName}/' & ${key} %}`;

export function xgboostImage(region: string): string {
  return `${XGBOOST_ACCOUNTS[region] ?? XGBOOST_ACCOUNTS['us-east-1']}.dkr.ecr.${region}.amazonaws.com/${XGBOOST_TAG}`;
}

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
  const train = trainJob(scope, props);
  const unknown = new sfn.Fail(scope, 'UnknownModel', { error: 'model_not_found', cause: 'the model is not declared by any program' });
  const known = sfn.Choice.jsonata(scope, 'IsKnown').when(sfn.Condition.jsonata('{% $exists($spec) %}'), champion).otherwise(unknown);
  const decide = sfn.Choice.jsonata(scope, 'Decide')
    .when(sfn.Condition.jsonata("{% $decision.status = 'champion' %}"), promote(scope, props).next(emitPromoted(scope, props)).next(new sfn.Succeed(scope, 'Promoted')))
    .otherwise(reject(scope, props).next(new sfn.Succeed(scope, 'Rejected')));
  const { own, features } = ownThenFeatures(scope, props);
  champion
    .next(readOwnerUnit(scope, 'ReadOwnerUnit', stateTableName(props.config), tableArn(props), "'PROGRAM#' & $spec.program"))
    .next(nextVersion(scope, props))
    .next(own)
    .next(features)
    .next(readManifest(scope, props))
    .next(checkLabels(scope, props, train));
  train
    .next(createModel(scope, props))
    .next(transformJob(scope, props))
    .next(runGlue(scope, 'Evaluate', props.trainJobName, {
      '--prefix': '{% $prefix %}', '--k': '{% $string($spec.budgetPerDay) %}', '--min_lift': '{% $string($spec.minLift) %}',
      '--model_artifact': '{% $artifact %}', '--trees_key': "{% 'models/' & $model & '/' & $string($version) & '/trees.json' %}",
      '--hyperparameters': `{% $string(${HYPER_EXPR}) %}`, '--xgboost': XGBOOST_TAG, '--unit': UNIT_ARG,
    }))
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

function ownThenFeatures(scope: Construct, props: TrainStateProps): { own: tasks.CallAwsService; features: tasks.GlueStartJobRun } {
  const features = runGlue(scope, 'Features', props.featuresJobName, {
    '--program': '{% $spec.program %}', '--dataset': '{% $spec.dataset %}', '--features_sql': '{% $spec.featuresSql %}', '--label': '{% $spec.label %}',
    '--run_day': '{% $day %}', '--unit': UNIT_ARG,
  });
  const own = ownModel(scope, props);
  own.addCatch(features, { errors: ['DynamoDb.ConditionalCheckFailedException'] });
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
    assign: { version: '{% $number($states.result.Attributes.next.N) %}', job: "{% 'ceap-' & $model & '-' & $states.result.Attributes.next.N %}" },
  });
}

function runGlue(scope: Construct, id: string, jobName: string, args: Record<string, string>): tasks.GlueStartJobRun {
  return tasks.GlueStartJobRun.jsonata(scope, id, {
    glueJobName: jobName,
    integrationPattern: sfn.IntegrationPattern.RUN_JOB,
    taskTimeout: sfn.Timeout.duration(Duration.minutes(30)),
    arguments: sfn.TaskInput.fromObject(args),
  });
}

function trainJob(scope: Construct, props: TrainStateProps): sfn.CustomState {
  return new sfn.CustomState(scope, 'Train', {
    stateJson: {
      Type: 'Task',
      Resource: 'arn:aws:states:::sagemaker:createTrainingJob.sync',
      Arguments: {
        TrainingJobName: '{% $job %}',
        RoleArn: props.sagemakerRole.roleArn,
        AlgorithmSpecification: { TrainingImage: xgboostImage(props.config.region), TrainingInputMode: 'File' },
        HyperParameters: `{% ${HYPER_EXPR} %}`,
        InputDataConfig: [{
          ChannelName: 'train',
          ContentType: 'text/csv',
          DataSource: { S3DataSource: { S3DataType: 'S3Prefix', S3Uri: s3Uri(props.artifacts, "$prefix & '/train.csv'") } },
        }],
        OutputDataConfig: { S3OutputPath: s3Uri(props.artifacts, "'models/' & $model & '/'"), KmsKeyId: props.key.keyArn },
        ResourceConfig: { InstanceCount: 1, InstanceType: 'ml.m5.large', VolumeSizeInGB: 10, VolumeKmsKeyId: props.key.keyArn },
        StoppingCondition: { MaxRuntimeInSeconds: 3600 },
      },
      Assign: { artifact: '{% $states.result.ModelArtifacts.S3ModelArtifacts %}' },
    },
  });
}

function createModel(scope: Construct, props: TrainStateProps): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, 'CreateModel', {
    service: 'sagemaker',
    action: 'createModel',
    parameters: {
      ModelName: '{% $job %}',
      ExecutionRoleArn: props.sagemakerRole.roleArn,
      PrimaryContainer: { Image: xgboostImage(props.config.region), ModelDataUrl: '{% $artifact %}' },
    },
    iamResources: [`arn:aws:sagemaker:${props.config.region}:${props.config.account}:model/ceap-*`],
  });
}

function transformJob(scope: Construct, props: TrainStateProps): sfn.CustomState {
  return new sfn.CustomState(scope, 'ScoreValidation', {
    stateJson: {
      Type: 'Task',
      Resource: 'arn:aws:states:::sagemaker:createTransformJob.sync',
      Arguments: {
        TransformJobName: '{% $job %}',
        ModelName: '{% $job %}',
        TransformInput: {
          ContentType: 'text/csv',
          SplitType: 'Line',
          DataSource: { S3DataSource: { S3DataType: 'S3Prefix', S3Uri: s3Uri(props.artifacts, "$prefix & '/score/'") } },
        },
        DataProcessing: { InputFilter: '$[1:]' },
        TransformOutput: { S3OutputPath: s3Uri(props.artifacts, "$prefix & '/predictions/'"), KmsKeyId: props.key.keyArn },
        TransformResources: { InstanceCount: 1, InstanceType: 'ml.m5.large', VolumeKmsKeyId: props.key.keyArn },
      },
    },
  });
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
  ['lift', 'lift'], ['precisionAtK', 'precision_at_k'], ['auc', 'auc'],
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
  const card = "{'M': {'metric': {'S': 'lift_at_budget'}, 'value': {'N': $string($scores.lift ? $scores.lift : 0)}, "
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
    + "'promotedAt': {'S': $states.context.State.EnteredTime}}}}";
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
        Detail: "{% $string({'model': $model, 'program': $spec.program, 'version': $version, 'previousVersion': $previous, 'lift': $decision.lift}) %}",
      }],
    },
    iamResources: [`arn:aws:events:${props.config.region}:${props.config.account}:event-bus/${busName(props.config)}`],
  });
}

function tableArn(props: TrainStateProps): string {
  return `arn:aws:dynamodb:${props.config.region}:${props.config.account}:table/${stateTableName(props.config)}`;
}
