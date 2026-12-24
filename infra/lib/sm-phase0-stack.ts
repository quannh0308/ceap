import * as path from 'path';
import { CfnOutput, Stack, StackProps, Tags } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import { Asset } from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';

export interface SmPhase0Props extends StackProps {
  readonly stage: string;
  readonly artifactsBucket: string;
  readonly artifactsKeyArn: string;
  readonly families: string[];
}

const IMAGE_REGISTRIES = ['683313688378', '763104351884'];

export class SmPhase0Stack extends Stack {
  constructor(scope: Construct, id: string, props: SmPhase0Props) {
    super(scope, id, props);
    Tags.of(this).add('ceap:phase0', 'true');
    Tags.of(this).add('ceap:stage', props.stage);
    const code = new Asset(this, 'DeepCode', {
      path: path.join(__dirname, '..', '..', 'jobs', 'src'),
      exclude: ['**/__pycache__', '**/*.pyc'],
    });
    const bucketArn = `arn:aws:s3:::${props.artifactsBucket}`;
    const shared = this.listShared(code, props.artifactsKeyArn);
    const boundary = new iam.ManagedPolicy(this, 'Boundary', {
      managedPolicyName: `ceap-${props.stage}-sm-phase0-boundary`,
      statements: [
        new iam.PolicyStatement({
          actions: ['s3:GetObject', 's3:PutObject', 's3:ListBucket'],
          resources: [bucketArn, `${bucketArn}/sagemaker/*`],
        }),
        ...shared,
      ],
    });
    for (const family of props.families) {
      const role = this.makeFamilyRole(family, props.stage, boundary, bucketArn);
      this.listShared(code, props.artifactsKeyArn).forEach((s) => role.addToPolicy(s));
      new CfnOutput(this, `Role${family.replace(/_/g, '')}`, { value: role.roleArn });
    }
    new CfnOutput(this, 'CodeUri', { value: code.s3ObjectUrl });
  }

  private makeFamilyRole(family: string, stage: string, boundary: iam.IManagedPolicy, bucketArn: string): iam.Role {
    const role = new iam.Role(this, `Family-${family}`, {
      roleName: `ceap-${stage}-sm-p0-${family.replace(/_/g, '-')}`,
      path: `/ceap/${stage}/sm/`,
      permissionsBoundary: boundary,
      assumedBy: new iam.ServicePrincipal('sagemaker.amazonaws.com', {
        conditions: { StringEquals: { 'aws:SourceAccount': this.account } },
      }),
    });
    role.addToPolicy(
      new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [`${bucketArn}/sagemaker/${family}/*`] }),
    );
    role.addToPolicy(
      new iam.PolicyStatement({
        actions: ['s3:ListBucket'],
        resources: [bucketArn],
        conditions: { StringLike: { 's3:prefix': [`sagemaker/${family}/*`] } },
      }),
    );
    return role;
  }

  private listShared(code: Asset, keyArn: string): iam.PolicyStatement[] {
    return [
      new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [code.bucket.arnForObjects(code.s3ObjectKey)] }),
      new iam.PolicyStatement({
        actions: ['s3:ListBucket'],
        resources: [code.bucket.bucketArn],
        conditions: { StringEquals: { 's3:prefix': code.s3ObjectKey } },
      }),
      new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [keyArn] }),
      new iam.PolicyStatement({ actions: ['ecr:GetAuthorizationToken', 'cloudwatch:PutMetricData'], resources: ['*'] }),
      new iam.PolicyStatement({
        actions: ['ecr:BatchGetImage', 'ecr:GetDownloadUrlForLayer', 'ecr:BatchCheckLayerAvailability'],
        resources: IMAGE_REGISTRIES.map((r) => `arn:aws:ecr:${this.region}:${r}:repository/*`),
      }),
      new iam.PolicyStatement({
        actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:DescribeLogStreams'],
        resources: [`arn:aws:logs:${this.region}:${this.account}:log-group:/aws/sagemaker/*`],
      }),
    ];
  }
}
