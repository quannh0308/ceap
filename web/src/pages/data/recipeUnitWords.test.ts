import { expect, test } from 'vitest';
import { blockRole, purposeWords, unitsOf } from './recipeWords';
import { consoleLink } from '../work/flowView';
import { serviceName } from '../work/flowDiagram';

test('a recipe on the rows of a table reads by its own row noun, not as people', () => {
  expect(unitsOf('row', 'card payments')).toBe('card payments');
  expect(unitsOf('row')).toBe('rows');
  expect(unitsOf('customer', 'dataset')).toBe('customers');
  expect(unitsOf('dataset', 'dataset')).toBe('rows');
  expect(purposeWords('classify', 'row')).toBe('Predict which');
  expect(purposeWords('classify', 'customer')).toBe('Predict who');
  expect(purposeWords('classify')).toBe('Predict which');
  expect(blockRole('filter', 'row', unitsOf('row', 'parcel shipments'))).toBe('Drops the parcel shipments that may not be asked.');
});

test('a train step that ran on SageMaker reads and links as SageMaker', () => {
  expect(serviceName('sagemaker')).toBe('Amazon SageMaker AI');
  const step = { name: 'Train the model', state: 'done', engineer: { service: 'sagemaker', resource: 's51-fit-7', states: [] } };
  expect(consoleLink('us-east-1', step as never)).toBe('https://us-east-1.console.aws.amazon.com/sagemaker/home?region=us-east-1#/jobs/s51-fit-7');
});
