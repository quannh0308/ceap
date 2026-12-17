import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface UploadProofProps {
  config: StageConfig;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

export const uploadProofName = (config: StageConfig): string => `ceap-${config.stage}-upload-proof`;

/** UploadProof is a test client for uploads in parts on a non-prod stage: a person invokes it with an API token, it generates a large CSV as it sends it, and it holds no AWS right but its logs and traces. */
export class UploadProof extends Construct {
  constructor(scope: Construct, id: string, props: UploadProofProps) {
    super(scope, id);
    const name = uploadProofName(props.config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The proof writes only its own log streams, and X-Ray needs *.' });
    new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role,
      memorySize: 2048,
      timeout: Duration.minutes(15),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
    });
  }
}
