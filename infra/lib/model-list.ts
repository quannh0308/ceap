import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { Construct } from 'constructs';
import { FLOW_ENDS, RECIPE_FLOWS, recipeMachineArn } from './recipe-states';
import { StageConfig } from './stage-config';

export function modelListRuleName(config: StageConfig): string {
  return `ceap-${config.stage}-model-list-changed`;
}

// addModelListRule tells the API function when a recipe flow ends, since a learn or score run that ends outside the
// API changes the stored Models list; the API marks the list changed and builds it again.
export function addModelListRule(scope: Construct, config: StageConfig, handler: lambda.IFunction): events.Rule {
  return new events.Rule(scope, 'ModelListChanged', {
    ruleName: modelListRuleName(config),
    description: 'Build the stored Models list again when a recipe flow ends',
    eventPattern: {
      source: ['aws.states'], detailType: ['Step Functions Execution Status Change'],
      detail: { status: FLOW_ENDS, stateMachineArn: RECIPE_FLOWS.map((f) => recipeMachineArn(config, f)) },
    },
    targets: [new targets.LambdaFunction(handler, { event: events.RuleTargetInput.fromObject({ modelsChanged: 'a recipe flow ended' }), retryAttempts: 3 })],
  });
}
