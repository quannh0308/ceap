import { App, Validations } from 'aws-cdk-lib';
import { AwsSolutionsChecks } from 'cdk-nag';
import { StageConfig } from '../lib/stage-config';

export const testConfig: StageConfig = {
  stage: 'test',
  account: '123456789012',
  region: 'eu-west-1',
  alarmEmail: 'ops@example.com',
  monthlyBudgetUsd: 20,
  removal: 'destroy',
};

export const env = { account: testConfig.account, region: testConfig.region };

export function newCheckedApp(): App {
  const app = new App();
  Validations.of(app).addPlugins(new AwsSolutionsChecks(app));
  return app;
}

export function expectNagClean(app: App): void {
  expect(() => app.synth()).not.toThrow();
}
