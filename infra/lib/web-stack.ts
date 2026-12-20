import { CfnOutput, Duration, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as cloudfront from 'aws-cdk-lib/aws-cloudfront';
import * as origins from 'aws-cdk-lib/aws-cloudfront-origins';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3deploy from 'aws-cdk-lib/aws-s3-deployment';
import { Construct } from 'constructs';
import { pickRemovalPolicy } from './foundation-stack';
import { StageConfig } from './stage-config';
import { acknowledgeDeploymentLambda } from './web-config';

export interface WebStackProps extends StackProps {
  config: StageConfig;
  distDir: string;
}

export function buildContentSecurityPolicy(region: string, landingBucket: string): string {
  return [
    "default-src 'self'",
    `connect-src 'self' https://*.execute-api.${region}.amazonaws.com https://*.auth.${region}.amazoncognito.com https://${landingBucket}.s3.${region}.amazonaws.com`,
    "img-src 'self' data:",
    "style-src 'self' 'unsafe-inline'",
    "frame-ancestors 'none'",
    "object-src 'none'",
  ].join('; ');
}

const NAG_REASONS: Record<string, string> = {
  'AwsSolutions-CFR1': 'The GUI serves customers in any country; sign-in is the access control.',
  'AwsSolutions-CFR2': 'WAF costs a monthly fee; the bucket holds only static files and the API has its own throttle.',
  'AwsSolutions-CFR3': 'Access logs need a log bucket with ACLs; the static GUI holds no data worth auditing.',
  'AwsSolutions-CFR4': 'The default CloudFront certificate is used until a stage brings its own domain.',
};

export class WebStack extends Stack {
  readonly bucket: s3.IBucket;
  readonly url: string;

  constructor(scope: Construct, id: string, props: WebStackProps) {
    super(scope, id, props);
    const { config } = props;
    this.bucket = this.createBucket(config);
    const distribution = this.createDistribution(config);
    this.url = `https://${distribution.distributionDomainName}`;
    const deployment = new s3deploy.BucketDeployment(this, 'Dist', {
      sources: [s3deploy.Source.asset(props.distDir, { exclude: ['config.json', 'mockServiceWorker.js'] })],
      destinationBucket: this.bucket,
      distribution,
      prune: false,
    });
    acknowledgeDeploymentLambda(deployment);
    for (const [id, reason] of Object.entries(NAG_REASONS)) {
      Validations.of(distribution).acknowledge({ id, reason });
    }
    Validations.of(this.bucket).acknowledge({ id: 'AwsSolutions-S1', reason: 'Server access logs add a log bucket; the GUI bucket holds only the build output.' });
    new CfnOutput(this, 'WebUrl', { key: 'WebUrl', value: this.url });
  }

  private createBucket(config: StageConfig): s3.Bucket {
    return new s3.Bucket(this, 'WebBucket', {
      bucketName: `ceap-${config.stage}-web-${config.account}`,
      encryption: s3.BucketEncryption.S3_MANAGED,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      enforceSSL: true,
      removalPolicy: pickRemovalPolicy(config),
      autoDeleteObjects: config.removal === 'destroy',
    });
  }

  private createDistribution(config: StageConfig): cloudfront.Distribution {
    const headers = new cloudfront.ResponseHeadersPolicy(this, 'Headers', {
      responseHeadersPolicyName: `ceap-${config.stage}-web-headers`,
      securityHeadersBehavior: {
        contentSecurityPolicy: { contentSecurityPolicy: buildContentSecurityPolicy(config.region, `ceap-${config.stage}-landing-${config.account}`), override: true },
        strictTransportSecurity: { accessControlMaxAge: Duration.days(365), includeSubdomains: true, override: true },
        contentTypeOptions: { override: true },
        frameOptions: { frameOption: cloudfront.HeadersFrameOption.DENY, override: true },
      },
    });
    return new cloudfront.Distribution(this, 'Distribution', {
      comment: `ceap-${config.stage}-web`,
      defaultRootObject: 'index.html',
      defaultBehavior: {
        origin: origins.S3BucketOrigin.withOriginAccessControl(this.bucket),
        viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
        responseHeadersPolicy: headers,
      },
      errorResponses: [{ httpStatus: 403, responseHttpStatus: 200, responsePagePath: '/index.html' }],
    });
  }
}
