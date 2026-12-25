import { buildBlockRunAppStatements } from './block-app';
import { Duration, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { MlSchedules } from './ml-schedules';
import { StageConfig } from './stage-config';
import { buildTrainStates } from './train-states';
import { grantGlueRuns } from './glue-run';
import { BrainStates } from './brain-states';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { pickRemovalPolicy } from './foundation-stack';
import { RecipeStates } from './recipe-states';
import * as iam from 'aws-cdk-lib/aws-iam';
import { recipeListsJobName } from './ingest-jobs';
import { RecipeEvents } from './recipe-events';
import { SageMakerNetwork } from './sm-network';
import { SageMakerRoles } from './sagemaker-roles';
import { SageMakerTrain } from './sagemaker-train';
import { Endpoints } from './endpoints';
import { AppRoles } from './app-roles';
import { EmbedJob, embedMachineName } from './embed-job';
import { RegistrySync, registrySyncArn, registrySyncName } from './registry-sync';

export const TRAIN_TIMEOUT_SECONDS = 3 * 3600;

export interface RankedProgram {
  program: string;
  model: string;
  dataset: string;
  featuresSql: string;
  label: string;
  budgetPerDay: number;
  minGainAtBudget: number;
  serving: string;
}

export interface MlStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  featuresJobName: string;
  trainJobName: string;
  scoreJobName: string;
  brainJobName: string;
  programs: RankedProgram[];
  blockRunCode: lambda.Code;
  recipeEventsCode: lambda.Code;
  registrySyncCode: lambda.Code;
  endpointsCode: lambda.Code;
}

export function trainMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-train`;
}

export class MlStack extends Stack {
  readonly stateMachine: sfn.StateMachine;
  readonly recipes: RecipeStates;
  readonly recipeEvents: RecipeEvents;
  readonly network: SageMakerNetwork;

  /** The SageMaker network names its own two zones, so synth needs no zone lookup in the stage account. */
  override get availabilityZones(): string[] {
    return [`${this.region}a`, `${this.region}b`];
  }

  constructor(scope: Construct, id: string, props: MlStackProps) {
    super(scope, id, props);
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'TrainLogs', {
      logGroupName: `/aws/vendedlogs/states/${trainMachineName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
    });
    this.stateMachine = new sfn.StateMachine(this, 'TrainMachine', {
      stateMachineName: trainMachineName(config),
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(buildTrainStates(this, props)),
      timeout: Duration.seconds(TRAIN_TIMEOUT_SECONDS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    this.grantWorkflow(props);
    grantGlueRuns(this.stateMachine.role, config, [props.featuresJobName, props.trainJobName]);
    new BrainStates(this, 'Brain', { config, brainJobName: props.brainJobName, key: props.key });
    this.recipes = new RecipeStates(this, 'Recipes', { config, key: props.key, artifacts: props.artifacts, code: props.blockRunCode, removalPolicy: pickRemovalPolicy(config) });
    this.recipes.blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'WriteListsToTheLake', actions: ['glue:StartJobRun'], resources: [`arn:aws:glue:${config.region}:${config.account}:job/${recipeListsJobName(config)}`] }));
    this.recipes.blockRun.addEnvironment('CEAP_LISTS_JOB', recipeListsJobName(config));
    this.recipeEvents = new RecipeEvents(this, 'RecipeEvents', { config, key: props.key, artifacts: props.artifacts, code: props.recipeEventsCode, removalPolicy: pickRemovalPolicy(config) });
    buildBlockRunAppStatements(props.artifacts).forEach((st) => this.recipes.blockRun.addToRolePolicy(st));
    new MlSchedules(this, 'Schedules', { config, stateMachine: this.stateMachine, scoreJobName: props.scoreJobName, programs: props.programs });
    this.network = new SageMakerNetwork(this, 'SageMakerNetwork', { config });
    const smTrain = new SageMakerTrain(this, 'SageMakerTrain', { config, blockRun: this.recipes.blockRun });
    new SageMakerRoles(this, 'SageMakerRoles', { config, train: smTrain, network: this.network, blockRun: this.recipes.blockRun });
    new Endpoints(this, 'Endpoints', {
      config, key: props.key, artifacts: props.artifacts, code: props.endpointsCode, network: this.network,
      blockRun: this.recipes.blockRun, recipeEvents: this.recipeEvents.fn, removalPolicy: pickRemovalPolicy(config),
    });
    this.wireRegistrySync(props);
    new AppRoles(this, 'AppRoles', { config, blockRun: this.recipes.blockRun, machines: Object.values(this.recipes.machines), artifacts: props.artifacts, key: props.key });
    this.recipes.blockRun.addEnvironment('CEAP_EMBED_MACHINE', embedMachineName(config));
    new EmbedJob(this, 'EmbedJob', { config });
  }

  private grantWorkflow(props: MlStackProps): void {
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Glue job runs and the model items need wildcards, and X-Ray and log delivery need *.',
    });
  }

  /** wireRegistrySync makes the registry sync Lambda and lets the block runner call it after a move. */
  private wireRegistrySync(props: MlStackProps): void {
    const { config } = props;
    new RegistrySync(this, 'RegistrySync', { config, key: props.key, artifacts: props.artifacts, code: props.registrySyncCode, removalPolicy: pickRemovalPolicy(config) });
    this.recipes.blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'InvokeRegistrySync', actions: ['lambda:InvokeFunction'], resources: [registrySyncArn(config)] }));
    this.recipes.blockRun.addEnvironment('CEAP_REGISTRY_SYNC_FUNCTION', registrySyncName(config));
  }
}
