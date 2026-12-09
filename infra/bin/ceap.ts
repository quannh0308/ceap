#!/usr/bin/env node
import { App, Validations } from 'aws-cdk-lib';
import { AwsSolutionsChecks } from 'cdk-nag';
import { buildApp } from '../lib/app';

const app = new App();
Validations.of(app).addPlugins(new AwsSolutionsChecks(app));
buildApp(app);
