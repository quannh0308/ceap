#!/usr/bin/env node
import { App } from 'aws-cdk-lib';
import { SmPhase0Stack } from '../lib/sm-phase0-stack';

const app = new App();
const stage = app.node.getContext('stage') as string;
new SmPhase0Stack(app, `ceap-${stage}-sm-phase0`, {
  env: { account: app.node.getContext('account') as string, region: app.node.getContext('region') as string },
  stage,
  artifactsBucket: app.node.getContext('artifactsBucket') as string,
  artifactsKeyArn: app.node.getContext('artifactsKeyArn') as string,
  families: (app.node.getContext('families') as string).split(','),
});
