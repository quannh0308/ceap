import { Match, Template } from 'aws-cdk-lib/assertions';
import { LANGUAGE_DETECTOR, buildEmbedDefinition } from '../lib/embed-job';
import { buildStacks, expectNagClean, newCheckedApp, testConfig } from './helpers';

const app = newCheckedApp();
const { ml } = buildStacks(app);
const template = Template.fromStack(ml);

test('the embed stack passes cdk-nag', () => {
  expectNagClean(app);
});

test('the Glue job ships the one personal patterns file beside the code and pins the language detector', () => {
  template.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-embed',
    SecurityConfiguration: 'ceap-test-glue',
    DefaultArguments: Match.objectLike({ '--personal_patterns': Match.anyValue(), '--additional-python-modules': Match.stringLikeRegexp(LANGUAGE_DETECTOR.replace(/\./g, '\\.')) }),
  });
});

test('Bedrock batch runs with its own role, trusted only from this account, on the embed prefix', () => {
  template.hasResourceProperties('AWS::IAM::Role', {
    RoleName: 'ceap-test-bedrock-batch',
    AssumeRolePolicyDocument: Match.objectLike({
      Statement: [Match.objectLike({ Principal: { Service: 'bedrock.amazonaws.com' }, Condition: { StringEquals: { 'aws:SourceAccount': testConfig.account } } })],
    }),
  });
});

test('the machine reserves each batch as bedrock_batch, passes only the batch role to Bedrock, and waits for the job', () => {
  const def = JSON.stringify(buildEmbedDefinition(testConfig, 'ceap-test-embed', 'arn:batch'));
  for (const part of ['createModelInvocationJob', 'getModelInvocationJob', '"kind":"bedrock_batch"', 'glue:startJobRun.sync', '"--step":"prepare"', '"--step":"collect"', 'PartiallyCompleted']) {
    expect(def).toContain(part);
  }
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: Match.objectLike({
      Statement: Match.arrayWith([Match.objectLike({ Action: 'iam:PassRole', Condition: { StringEquals: { 'iam:PassedToService': 'bedrock.amazonaws.com' } } })]),
    }),
  });
});

test('the Glue job may add only COST# ledger items', () => {
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: Match.objectLike({
      Statement: Match.arrayWith([Match.objectLike({ Action: 'dynamodb:UpdateItem', Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['COST#*'] } } })]),
    }),
  });
});

test('a batch Map item assigns no variable its parent machine already assigns', () => {
  type States = Record<string, { Assign?: Record<string, string>; ItemProcessor?: { States: States } }>;
  const def = buildEmbedDefinition(testConfig, 'ceap-test-embed', 'arn:batch') as unknown as { States: States };
  const names = (states: States) => Object.values(states).flatMap((st) => Object.keys(st.Assign ?? {}));
  const outer = names(def.States);
  const inner = names(def.States.Batches.ItemProcessor?.States ?? {});
  expect(inner.filter((n) => outer.includes(n))).toEqual([]);
});
