import { Match, Template } from 'aws-cdk-lib/assertions';
import { RECIPE_EVENTS_CONCURRENCY } from '../lib/recipe-events';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const app = newCheckedApp();
const stacks = buildStacks(app);
expectNagClean(app);
const ml = Template.fromStack(stacks.ml);
const control = Template.fromStack(stacks.control);

test('the reactive lane is one function fed by a queue with a dead-letter queue', () => {
  ml.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-recipe-events',
    Environment: { Variables: Match.objectLike({ CEAP_RECIPE_SCORE_MACHINE: Match.stringLikeRegexp('stateMachine:ceap-test-recipe-score$') }) },
  });
  ml.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'ceap-test-recipe-events', RedrivePolicy: Match.objectLike({ maxReceiveCount: 3 }) });
  ml.hasResourceProperties('AWS::Lambda::EventSourceMapping', { FunctionResponseTypes: ['ReportBatchItemFailures'], ScalingConfig: { MaximumConcurrency: RECIPE_EVENTS_CONCURRENCY } });
});

test('the lane writes only EVENT# items, starts only the score flow and is denied the arm secrets', () => {
  const policy = (statement: object) => ml.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike(statement)]) },
    Roles: [Match.objectLike({ Ref: Match.stringLikeRegexp('RecipeEventsRole') })],
  });
  policy({ Sid: 'EventDedup', Action: ['dynamodb:PutItem', 'dynamodb:DeleteItem'], Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['EVENT#*'] } } });
  policy({ Action: 'states:StartExecution', Resource: Match.stringLikeRegexp('stateMachine:ceap-test-recipe-score$') });
  policy({ Effect: 'Deny', Sid: 'DenyArmSecrets', Resource: Match.stringLikeRegexp('recipe-arms') });
});

test('the API calls the reactive lane by name', () => {
  control.hasResourceProperties('AWS::Lambda::Function', { Environment: { Variables: Match.objectLike({ CEAP_RECIPE_EVENTS_FUNCTION: 'ceap-test-recipe-events' }) } });
  control.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({ Action: 'lambda:InvokeFunction', Resource: Match.stringLikeRegexp('function:ceap-test-recipe-events$') })]) },
  });
});
