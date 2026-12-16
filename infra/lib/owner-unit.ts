import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';

export const ROOT_UNIT = 'u_root';
export const UNIT_ARG = '{% $unit %}';

// readOwnerUnit reads the owner item of one object and assigns $unit, the root unit when the object has none yet.
// pk is a JSONata string expression such as "'DATASET#' & $id".
export function readOwnerUnit(scope: Construct, id: string, tableName: string, tableArn: string, pk: string): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, id, {
    service: 'dynamodb',
    action: 'getItem',
    parameters: { TableName: tableName, Key: `{% {'pk': {'S': ${pk}}, 'sk': {'S': 'OWNER'}} %}` },
    iamResources: [tableArn],
    iamAction: 'dynamodb:GetItem',
    assign: { unit: `{% $exists($states.result.Item.unit) ? $states.result.Item.unit.S : '${ROOT_UNIT}' %}` },
  });
}
