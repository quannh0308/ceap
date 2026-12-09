import { App } from 'aws-cdk-lib';
import { FoundationStack } from './foundation-stack';
import { loadStageConfig } from './stage-config';

export function buildApp(app: App): App {
  const config = loadStageConfig(app);
  const env = { account: config.account, region: config.region };
  new FoundationStack(app, `ceap-${config.stage}-foundation`, { env, config });
  return app;
}
