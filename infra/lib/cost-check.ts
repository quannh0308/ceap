import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

const COST_PREFIX = 'COST#';
const CHECK_DAY = '2';
const CHECK_HOUR_UTC = '6';

export interface CostCheckProps {
  config: StageConfig;
  table: dynamodb.ITableV2;
  key: kms.IKey;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

/** CostCheck runs on the 2nd of each month: it compares last month's ledger total with Cost Explorer for ceap:stage. */
export class CostCheck extends Construct {
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: CostCheckProps) {
    super(scope, id);
    const { config } = props;
    const name = `ceap-${config.stage}-cost-check`;
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    buildCostCheckStatements(props).forEach((st) => role.addToPolicy(st));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Cost Explorer reads take no resource ARN; the ledger items sit under COST#; X-Ray needs *.' });
    this.fn = new lambda.Function(this, 'Fn', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, handler: 'bootstrap', role,
      code: props.code, memorySize: 128, timeout: Duration.minutes(1), logGroup, tracing: lambda.Tracing.ACTIVE,
      environment: { CEAP_STAGE: config.stage, CEAP_TABLE_NAME: props.table.tableName },
    });
    new events.Rule(this, 'Monthly', {
      ruleName: `ceap-${config.stage}-cost-check-monthly`, description: "Compare CEAP's cost ledger with Cost Explorer for ceap:stage",
      schedule: events.Schedule.cron({ minute: '0', hour: CHECK_HOUR_UTC, day: CHECK_DAY }),
      targets: [new targets.LambdaFunction(this.fn, { retryAttempts: 2 })],
    });
  }
}

/** buildCostCheckStatements let the check read Cost Explorer and the tag state, read COST#_all days and write the month. */
export function buildCostCheckStatements(props: { table: dynamodb.ITableV2; key: kms.IKey }): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['ce:GetCostAndUsage', 'ce:ListCostAllocationTags'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:Query', 'dynamodb:PutItem'], resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${COST_PREFIX}_all`, `${COST_PREFIX}_stage`] } },
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
  ];
}
