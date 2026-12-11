import fc from 'fast-check';
import { label, lower, readableName, WORDS } from './words';

test('label uses the word table', () => {
  expect(label('dry_run')).toBe('Practice run');
  expect(label('holdout')).toBe('Control group');
  expect(label('exclude:not_delivered')).toBe('Not delivered');
  expect(label('READY')).toBe('Ready');
  expect(label('some_new_term')).toBe('Some new term');
  expect(label('FRESH_STATE')).toBe('Fresh state');
  expect(label('__')).toBe('Unknown');
  expect(lower('dry_run')).toBe('practice run');
  expect(readableName('catalog-fill-full')).toBe('Catalog fill full');
  expect(readableName('csv-url-connector')).toBe('CSV URL connector');
  expect(readableName('github-route')).toBe('GitHub route');
  expect(readableName('slack-ask')).toBe('Slack ask');
  expect(readableName('nyc_taxi')).toBe('NYC taxi');
  expect(readableName('paysim')).toBe('PaySim');
});

test('every label is plain words starting with a capital', () => {
  const term = fc.stringMatching(/^[a-zA-Z][a-zA-Z0-9_:-]{0,30}$/);
  fc.assert(
    fc.property(term, (t) => {
      const text = label(t);
      return text.length > 0 && !/[_:]/.test(text) && /^[A-Z]/.test(text);
    }),
  );
  for (const value of Object.values(WORDS)) expect(value).toMatch(/^[A-Z]/);
});
