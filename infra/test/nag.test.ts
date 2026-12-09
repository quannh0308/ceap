import { Stack } from 'aws-cdk-lib';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { newCheckedApp } from './helpers';

test('cdk-nag fails synth on an unacknowledged finding', () => {
  const app = newCheckedApp();
  new s3.Bucket(new Stack(app, 'ceap-test-nag'), 'Plain');
  expect(() => app.synth()).toThrow(/AwsSolutions-S1/);
});
