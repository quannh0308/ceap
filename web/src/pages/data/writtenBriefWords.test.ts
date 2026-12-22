import { builtLines, costLine, costParts, describeRun, describePhone, localClock, localTime, testWork } from './writtenBriefWords';

test('the Built fold says each data item in plain words, with no flow steps, test work or AWS store names', () => {
  const lines = builtLines([
    { purpose: 'your card payments, as loaded', store: 'S3 Tables', size: '258 MB' },
    { purpose: 'landing files', store: 'S3', size: '311 MB' },
    { purpose: 'knowledge entries for Ask CEAP', store: 'S3 Vectors', size: '129 KB' },
    { purpose: 'Understand with models: Build the profiles', store: 'Step Functions' },
    { purpose: 'Lane T: card fraud, train check: learn: Read the data', store: 'Step Functions' },
    { purpose: 'data tables', store: 'DynamoDB', count: 12 },
    { purpose: 'model runs', store: 'DynamoDB', count: 6 },
    { purpose: 'personal tables', store: 'DynamoDB', count: 0 },
  ]);
  expect(lines).toEqual(['your card payments, as loaded: 258 MB', 'landing files: 311 MB (files)', 'knowledge entries for Ask CEAP: 129 KB (search index)', 'model runs: 6']);
  expect(lines.join(' ')).not.toMatch(/S3|DynamoDB|Step Functions|Lane T/);
});

test('a cost part and the parts not counted read in plain words', () => {
  expect(costLine('glue', 0.8779)).toBe('Data jobs: about 0.88 USD');
  expect(costParts(['Lambda', 'Step Functions', 'DynamoDB', 'CloudWatch', 'data transfer'])).toBe("the API, the workflows, CEAP's records, logs, data transfer");
});

test('a run line reads its times in local words, not ISO', () => {
  const line = describeRun({ trigger: 'after each new version', title: 'Understand with models', services: ['Glue'], last: '2026-12-20T22:38:58Z' });
  expect(line).toMatch(/^After each new version: Understand with models, last \d{1,2} Dec(, | )\d{2}:\d{2}\.$/);
  expect(line).not.toMatch(/T22|Z\b|Glue/);
  expect(localTime('2016-01-23T00:00:00Z', new Date('2026-12-22T00:00:00Z'))).toMatch(/2016/);
  expect(localTime('not a time')).toBe('not a time');
});

test('a schedule clock stays in UTC for a UTC reader and test work is told apart', () => {
  const utc = { getTimezoneOffset: () => 0 } as Date;
  expect(localClock('daily at 04:00 UTC', utc)).toBe('daily at 04:00 UTC');
  expect(testWork('Lane T: card fraud, train check: learn')).toBe(true);
  expect(testWork('S50r reactive')).toBe(true);
  expect(testWork('Understand with models')).toBe(false);
});

test('a phone reads the plain Built sentence', () => {
  expect(describePhone('built', 'Built 12 data tables (623 MB), 4 model finders and 21 knowledge entries. More')).toBe('Built 12 tables, 623 MB.');
});
