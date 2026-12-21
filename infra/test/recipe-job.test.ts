import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { RECIPE_MODULES } from '../lib/ingest-jobs';
import { buildStacks } from './helpers';

const data = Template.fromStack(buildStacks(new App()).data);

function roleOf(name: string): string {
  return Object.keys(data.findResources('AWS::IAM::Role', { Properties: { RoleName: name } }))[0];
}

type Statement = { Action: string | string[]; Resource: unknown };

function statementsOf(role: string): Statement[] {
  return Object.values(data.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(role))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

test('the recipe job runs as the glue role with xgboost, pyyaml and scikit-learn pinned', () => {
  expect(RECIPE_MODULES).toBe('xgboost==2.1.3,pyyaml==6.0.4,scikit-learn==1.5.2');
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-recipe',
    Role: { 'Fn::GetAtt': [roleOf('ceap-test-glue-eu-west-1'), 'Arn'] },
    DefaultArguments: Match.objectLike({ '--additional-python-modules': RECIPE_MODULES, '--state_table': 'ceap-test-state', '--conf': 'spark.driver.maxResultSize=8g' }),
  });
});

test('the glue role reads and writes run outputs only under executions/', () => {
  const runs = statementsOf(roleOf('ceap-test-glue-eu-west-1')).filter((s) => JSON.stringify(s.Resource).includes('/executions/'));
  expect(runs).toHaveLength(1);
  expect(runs[0].Action).toEqual(['s3:GetObject', 's3:PutObject']);
  expect(JSON.stringify(runs[0].Resource)).toMatch(/"\/executions\/\*"\]/);
});

test('the program train workflow never moves a champion that a recipe owns', () => {
  const ml = Template.fromStack(buildStacks(new App()).ml);
  const machine = Object.values(ml.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-train' } }))[0];
  expect(JSON.stringify(machine.Properties.DefinitionString)).toContain('attribute_not_exists(recipeCopy)');
});

test('experiment trials run on their own Flex job with the recipe job role and modules', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-recipe-trial',
    ExecutionClass: 'FLEX',
    Role: { 'Fn::GetAtt': [roleOf('ceap-test-glue-eu-west-1'), 'Arn'] },
    DefaultArguments: Match.objectLike({ '--additional-python-modules': RECIPE_MODULES }),
  });
  data.hasResourceProperties('AWS::Glue::Job', { Name: 'ceap-test-recipe', ExecutionClass: Match.absent() });
});
