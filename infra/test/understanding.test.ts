import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

type Statement = { Action: string | string[]; Resource: unknown };

function roleStatements(prefix: string): Statement[] {
  const out: Statement[] = [];
  for (const kind of ['AWS::IAM::Policy', 'AWS::IAM::ManagedPolicy']) {
    for (const [id, p] of Object.entries(template.findResources(kind))) {
      if (id.startsWith(prefix)) out.push(...(p.Properties.PolicyDocument.Statement as Statement[]));
    }
  }
  return out;
}

function actions(statements: Statement[]): string[] {
  return statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action]));
}

test('the knowledge base sits on one S3 Vectors index of Titan V2 vectors with the Bedrock keys not filterable', () => {
  template.hasResourceProperties('AWS::S3Vectors::VectorBucket', { VectorBucketName: 'ceap-test-understanding' });
  template.hasResourceProperties('AWS::S3Vectors::Index', {
    IndexName: 'entries', DataType: 'float32', Dimension: 1024, DistanceMetric: 'cosine',
    MetadataConfiguration: { NonFilterableMetadataKeys: ['AMAZON_BEDROCK_TEXT', 'AMAZON_BEDROCK_METADATA'] },
  });
  template.hasResourceProperties('AWS::Bedrock::KnowledgeBase', {
    Name: 'ceap-test-understanding',
    KnowledgeBaseConfiguration: Match.objectLike({ Type: 'VECTOR' }),
    StorageConfiguration: Match.objectLike({ Type: 'S3_VECTORS' }),
  });
  template.hasResourceProperties('AWS::Bedrock::DataSource', {
    DataSourceConfiguration: { Type: 'CUSTOM' },
    VectorIngestionConfiguration: { ChunkingConfiguration: { ChunkingStrategy: 'NONE' } },
  });
});

test('the API searches and writes entries; the MCP role only searches; neither gets a store grant', () => {
  const api = actions(roleStatements('ApiRole'));
  const mcp = actions(roleStatements('McpRole'));
  expect(api).toEqual(expect.arrayContaining(['bedrock:Retrieve', 'bedrock:IngestKnowledgeBaseDocuments', 'bedrock:DeleteKnowledgeBaseDocuments']));
  expect(mcp).toContain('bedrock:Retrieve');
  expect(mcp).not.toContain('bedrock:IngestKnowledgeBaseDocuments');
  for (const a of [...api, ...mcp]) expect(a.startsWith('s3vectors:')).toBe(false);
});

test('the API and MCP functions carry the knowledge base, the ask model and the heavy runner', () => {
  for (const name of ['ceap-test-api', 'ceap-test-mcp']) {
    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: name,
      Environment: { Variables: Match.objectLike({ CEAP_ASK_MODEL_ID: Match.stringLikeRegexp('^us\\.anthropic\\.claude-sonnet'), CEAP_ASK_WORDS_MODEL_ID: Match.stringLikeRegexp('^us\\.anthropic\\.claude-haiku'), CEAP_KB_ID: Match.anyValue(), CEAP_HEAVY_QUERY_FUNCTION: 'ceap-test-heavy-query' }) },
    });
  }
});
