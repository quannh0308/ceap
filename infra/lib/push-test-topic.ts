import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as subs from 'aws-cdk-lib/aws-sns-subscriptions';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export function pushTestTopicName(config: StageConfig): string {
  return `ceap-${config.stage}-push-plans-test`;
}

export interface PushTestTopicProps {
  config: StageConfig;
  key: kms.IKey;
  removalPolicy: RemovalPolicy;
}

/** PushTestTopic is where a peak push replay sends its plan: a topic only a test queue reads, never a rider's app. */
export class PushTestTopic extends Construct {
  readonly topic: sns.Topic;
  readonly queue: sqs.Queue;

  constructor(scope: Construct, id: string, props: PushTestTopicProps) {
    super(scope, id);
    const name = pushTestTopicName(props.config);
    this.topic = new sns.Topic(this, 'Topic', { topicName: name, enforceSSL: true, masterKey: props.key });
    this.queue = new sqs.Queue(this, 'Queue', {
      queueName: name, encryption: sqs.QueueEncryption.SQS_MANAGED, enforceSSL: true, retentionPeriod: Duration.days(14), removalPolicy: props.removalPolicy,
    });
    this.topic.addSubscription(new subs.SqsSubscription(this.queue, { rawMessageDelivery: true }));
    Validations.of(this.queue).acknowledge({ id: 'AwsSolutions-SQS3', reason: 'The test queue only holds replay plans for a person to read; nothing consumes it, so nothing can fail to a dead-letter queue.' });
  }

  publishStatement(): iam.PolicyStatement {
    return new iam.PolicyStatement({ actions: ['sns:Publish'], resources: [this.topic.topicArn] });
  }
}
