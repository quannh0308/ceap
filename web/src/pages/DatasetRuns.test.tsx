import type { components } from '../api/schema';
import { runsLine } from './DatasetPage';

type Dataset = components['schemas']['Dataset'];

const base: Dataset = { id: 'hdfs_logs', version: 1, status: 'READY', table: 'ceap.ds_hdfs_logs', rowCount: 11175629, columnCount: 17, reason: null, schema: {} as Dataset['schema'] };

test('an append dataset names its version and runs', () => {
  expect(runsLine({ ...base, kind: 'append', runs: 9 })).toBe('version 1, run 9 of 9, ');
});

test('a snapshot dataset says nothing about runs', () => {
  expect(runsLine(base)).toBe('');
  expect(runsLine({ ...base, kind: 'append' })).toBe('');
});
