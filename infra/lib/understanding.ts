import { RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as bedrock from 'aws-cdk-lib/aws-bedrock';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3vectors from 'aws-cdk-lib/aws-s3vectors';
import { Construct } from 'constructs';

import { EMBEDDING_MODEL } from './api-access';
import { StageConfig } from './stage-config';

export const ENTRY_DIMENSIONS = 1024;
export const ASK_MODEL = 'anthropic.claude-sonnet-4-6';
export const ASK_PROFILE = `us.${ASK_MODEL}`;
export const WORDS_MODEL = 'anthropic.claude-haiku-4-5-20251001-v1:0';
export const WORDS_PROFILE = `us.${WORDS_MODEL}`;
export const ASK_PROFILE_REGIONS = ['us-east-1', 'us-east-2', 'us-west-2'];

export interface UnderstandingProps {
  config: StageConfig;
  removalPolicy: RemovalPolicy;
}

export function understandingName(config: StageConfig): string {
  return `ceap-${config.stage}-understanding`;
}

/**
 * Understanding is the knowledge base of what CEAP understood: one S3 Vectors index with no minimum cost, one Bedrock
 * knowledge base on it and one custom data source CEAP writes to directly. It holds CEAP's understanding only.
 */
export class Understanding extends Construct {
  readonly knowledgeBaseId: string;
  readonly knowledgeBaseArn: string;
  readonly dataSourceId: string;

  constructor(scope: Construct, id: string, props: UnderstandingProps) {
    super(scope, id);
    const name = understandingName(props.config);
    const bucket = new s3vectors.CfnVectorBucket(this, 'Vectors', { vectorBucketName: name });
    bucket.applyRemovalPolicy(props.removalPolicy);
    const index = new s3vectors.CfnIndex(this, 'Index', {
      vectorBucketName: name, indexName: 'entries', dataType: 'float32', dimension: ENTRY_DIMENSIONS, distanceMetric: 'cosine',
      metadataConfiguration: { nonFilterableMetadataKeys: ['AMAZON_BEDROCK_TEXT', 'AMAZON_BEDROCK_METADATA'] },
    });
    index.addResourceDependency(bucket);
    index.applyRemovalPolicy(props.removalPolicy);
    const role = this.createRole(props.config, name);
    const kb = new bedrock.CfnKnowledgeBase(this, 'KnowledgeBase', {
      name, roleArn: role.roleArn, description: 'What CEAP understood about each family: never raw rows.',
      knowledgeBaseConfiguration: {
        type: 'VECTOR',
        vectorKnowledgeBaseConfiguration: {
          embeddingModelArn: `arn:aws:bedrock:${props.config.region}::foundation-model/${EMBEDDING_MODEL}`,
          embeddingModelConfiguration: { bedrockEmbeddingModelConfiguration: { dimensions: ENTRY_DIMENSIONS, embeddingDataType: 'FLOAT32' } },
        },
      },
      storageConfiguration: { type: 'S3_VECTORS', s3VectorsConfiguration: { indexArn: index.attrIndexArn, vectorBucketArn: bucket.attrVectorBucketArn } },
    });
    kb.node.addDependency(role);
    const source = new bedrock.CfnDataSource(this, 'Entries', {
      knowledgeBaseId: kb.attrKnowledgeBaseId, name: `${name}-entries`, dataSourceConfiguration: { type: 'CUSTOM' },
      vectorIngestionConfiguration: { chunkingConfiguration: { chunkingStrategy: 'NONE' } },
    });
    this.knowledgeBaseId = kb.attrKnowledgeBaseId;
    this.knowledgeBaseArn = kb.attrKnowledgeBaseArn;
    this.dataSourceId = source.attrDataSourceId;
  }

  private createRole(config: StageConfig, name: string): iam.Role {
    const arn = `arn:aws:s3vectors:${config.region}:${config.account}:bucket/${name}`;
    const role = new iam.Role(this, 'Role', {
      roleName: `${name}-kb`,
      assumedBy: new iam.ServicePrincipal('bedrock.amazonaws.com', { conditions: { StringEquals: { 'aws:SourceAccount': config.account } } }),
    });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['bedrock:InvokeModel'], resources: [`arn:aws:bedrock:${config.region}::foundation-model/${EMBEDDING_MODEL}`] }));
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['s3vectors:PutVectors', 's3vectors:GetVectors', 's3vectors:QueryVectors', 's3vectors:DeleteVectors', 's3vectors:GetIndex', 's3vectors:ListVectors'],
      resources: [arn, `${arn}/index/*`],
    }));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The knowledge base reads and writes the vectors of its one index under its one bucket.' });
    return role;
  }

  /** readStatements let a caller search the knowledge base: the API and MCP roles get no direct store grant. */
  readStatements(): iam.PolicyStatement[] {
    return [new iam.PolicyStatement({ actions: ['bedrock:Retrieve'], resources: [this.knowledgeBaseArn] })];
  }

  /** writeStatements let the API write and delete entries for the refresh. */
  writeStatements(): iam.PolicyStatement[] {
    return [new iam.PolicyStatement({
      actions: ['bedrock:IngestKnowledgeBaseDocuments', 'bedrock:DeleteKnowledgeBaseDocuments', 'bedrock:GetKnowledgeBaseDocuments', 'bedrock:StartIngestionJob'],
      resources: [this.knowledgeBaseArn],
    })];
  }
}

/** buildAskModelStatements let a role call the free ask model through its cross-region inference profile. */
export function buildAskModelStatements(config: StageConfig): iam.PolicyStatement[] {
  return [new iam.PolicyStatement({
    actions: ['bedrock:InvokeModel'],
    resources: [ASK_MODEL, WORDS_MODEL].flatMap((m) => [
      `arn:aws:bedrock:${config.region}:${config.account}:inference-profile/us.${m}`,
      ...ASK_PROFILE_REGIONS.map((r) => `arn:aws:bedrock:${r}::foundation-model/${m}`),
    ]),
  })];
}
