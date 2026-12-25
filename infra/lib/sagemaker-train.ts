import * as fs from 'fs';
import * as path from 'path';
import { Duration, Fn, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as codebuild from 'aws-cdk-lib/aws-codebuild';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3deploy from 'aws-cdk-lib/aws-s3-deployment';
import { acknowledgeDeploymentLambda } from './web-config';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

const DEEP = path.join(__dirname, '..', '..', 'jobs', 'src', 'ceap_jobs', 'deep');
export const MODEL_CACHE_PREFIX = 'model-cache';
/** Every code bundle a deploy publishes stays under this prefix, so a job planned before a deploy still reads its own. */
export const CODE_PREFIX = 'sagemaker-code';

/** The pinned AWS images of SageMaker jobs, by role, each with its digest; deep/images.json is their one source. */
export function pinnedImages(): Record<string, string> {
  const raw = JSON.parse(fs.readFileSync(path.join(DEEP, 'images.json'), 'utf8')) as Record<string, unknown>;
  return Object.fromEntries(Object.entries(raw).filter(([, v]) => typeof v === 'string')) as Record<string, string>;
}

/** The fine-tune bases the model cache holds, each pinned to a revision and a licence; deep/bases.json is their source. */
export function cachedBases(): Record<string, { repo: string; revision: string; licence: string; files: string[] }> {
  return JSON.parse(fs.readFileSync(path.join(DEEP, 'bases.json'), 'utf8'));
}

export function artifactsBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-artifacts-${config.account}`;
}

/** artifactsKeyUse lets a role encrypt and decrypt with the stage's artifacts key, found by its alias. */
export function artifactsKeyUse(config: StageConfig, actions = ['kms:Decrypt', 'kms:GenerateDataKey']): iam.PolicyStatement {
  return new iam.PolicyStatement({
    actions, resources: [`arn:aws:kms:${config.region}:${config.account}:key/*`],
    conditions: { 'ForAnyValue:StringEquals': { 'kms:ResourceAliases': `alias/ceap-${config.stage}` } },
  });
}

export interface SageMakerTrainProps {
  config: StageConfig;
  /** The recipe block Lambda that plans SageMaker candidates; given, it gets the code, cache and image settings. */
  blockRun?: lambda.Function;
}

/**
 * SageMakerTrain is what every CEAP training job reads besides its data: the source bundle (CEAP's jobs code as one
 * zip), the pinned images, and the model cache of fine-tune bases, filled off the host by a CodeBuild project so that
 * jobs in the private network never reach the internet.
 */
export class SageMakerTrain extends Construct {
  readonly codeUri: string;
  readonly codeKeys: string;
  readonly cacheBuild: codebuild.Project;
  readonly cacheUri: string;

  constructor(scope: Construct, id: string, readonly props: SageMakerTrainProps) {
    super(scope, id);
    const { config } = props;
    const bucket = artifactsBucketName(config);
    const copy = new s3deploy.BucketDeployment(this, 'Code', {
      sources: [s3deploy.Source.asset(path.join(__dirname, '..', '..', 'jobs', 'src'), { exclude: ['**/__pycache__', '**/*.pyc', '**/*.egg-info'] })],
      destinationBucket: s3.Bucket.fromBucketName(this, 'Artifacts', bucket),
      destinationKeyPrefix: `${CODE_PREFIX}/`,
      extract: false,
      prune: false,
      retainOnDelete: true,
      memoryLimit: 512,
    });
    copy.handlerRole.addToPrincipalPolicy(artifactsKeyUse(config, ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt']));
    acknowledgeDeploymentLambda(copy);
    this.codeUri = `s3://${bucket}/${CODE_PREFIX}/${Fn.select(0, copy.objectKeys)}`;
    this.codeKeys = `arn:aws:s3:::${bucket}/${CODE_PREFIX}/*`;
    this.cacheUri = `s3://${bucket}/${MODEL_CACHE_PREFIX}`;
    this.cacheBuild = this.buildCache(config, bucket);
    if (props.blockRun) {
      props.blockRun.addEnvironment('CEAP_SM_CODE_URI', this.codeUri);
      props.blockRun.addEnvironment('CEAP_SM_CACHE', this.cacheUri);
      props.blockRun.addEnvironment('CEAP_SM_IMAGES', JSON.stringify(pinnedImages()));
      props.blockRun.addToRolePolicy(new iam.PolicyStatement({ actions: ['servicequotas:GetServiceQuota', 'servicequotas:ListServiceQuotas'], resources: ['*'] }));
      Validations.of(props.blockRun.role ?? props.blockRun).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Service Quotas reads take *; they change nothing.' });
    }
  }

  /** buildCache downloads each pinned base once into the cache with its licence; run it after a base is added. */
  private buildCache(config: StageConfig, bucket: string): codebuild.Project {
    const bases = cachedBases();
    const commands = Object.entries(bases).flatMap(([name, b]) => [
      `python3 -c "from huggingface_hub import snapshot_download as s; s('${b.repo}', revision='${b.revision}', local_dir='/tmp/${name}', allow_patterns=[${b.files.map((f) => `'${f}'`).join(', ')}])"`,
      `echo '${JSON.stringify({ repo: b.repo, revision: b.revision, licence: b.licence })}' > /tmp/${name}/ceap-base.json`,
      `rm -rf /tmp/${name}/.cache`,
      `aws s3 sync /tmp/${name} s3://${bucket}/${MODEL_CACHE_PREFIX}/${name}/ --delete --only-show-errors`,
    ]);
    const logGroup = new logs.LogGroup(this, 'CacheLogs', {
      logGroupName: `ceap-${config.stage}-sm-cache`, retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: config.removal === 'retain' ? RemovalPolicy.RETAIN : RemovalPolicy.DESTROY,
    });
    const project = new codebuild.Project(this, 'Cache', {
      projectName: `ceap-${config.stage}-sm-cache`,
      description: 'Fills the CEAP SageMaker model cache with the pinned fine-tune bases, off the host',
      environment: { buildImage: codebuild.LinuxBuildImage.STANDARD_7_0, computeType: codebuild.ComputeType.SMALL },
      timeout: Duration.hours(1),
      logging: { cloudWatch: { logGroup } },
      encryptionKey: kms.Alias.fromAliasName(this, 'Key', `alias/ceap-${config.stage}`),
      buildSpec: codebuild.BuildSpec.fromObject({
        version: '0.2',
        phases: { install: { commands: ['pip install -q huggingface_hub==0.26.5'] }, build: { commands } },
      }),
    });
    project.addToRolePolicy(new iam.PolicyStatement({
      actions: ['s3:PutObject', 's3:GetObject', 's3:DeleteObject'], resources: [`arn:aws:s3:::${bucket}/${MODEL_CACHE_PREFIX}/*`],
    }));
    project.addToRolePolicy(new iam.PolicyStatement({
      actions: ['s3:ListBucket'], resources: [`arn:aws:s3:::${bucket}`], conditions: { StringLike: { 's3:prefix': [`${MODEL_CACHE_PREFIX}/*`] } },
    }));
    project.addToRolePolicy(artifactsKeyUse(config));
    Validations.of(project).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The cache build writes only the model-cache prefix; the key is found by its stage alias; report groups are its own.' });
    return project;
  }
}
