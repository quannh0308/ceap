import { plainWords, ruleWords } from './plainWords';

test('owner text names columns, rules and code values in words', () => {
  expect(plainWords('Which rides does the taxi-tip model rank highest for "tip_amount >= 0.2 * fare_amount on the rows where payment_type = 1"?'))
    .toBe('Which rides does the taxi-tip model rank highest for "a tip of at least 20% of the fare on the rows where the rider paid by card"?');
  expect(plainWords('Use chip Swipe Transaction holds 62.7% of rows')).toBe('Swipe payments hold 62.7% of rows');
  expect(plainWords('The PRIJEM type has the largest share; VYDAJ 45.1%; VYBER KARTOU and VYBER.')).toBe('The money in type has the largest share; money out 45.1%; card withdrawal and cash withdrawal.');
  expect(plainWords('WARN lines at template id t15')).toBe('WARN lines at log template t15');
  expect(plainWords('Which template id has the most WARN lines? Among 35 template id values, template id t15 leads.')).toBe('Which log template has the most WARN lines? Among 35 log template values, log template t15 leads.');
  expect(plainWords('Every pu location should meet its goal')).toBe('Every pickup zone should meet its goal');
  expect(plainWords('city taxi trips (from the tpep_pickup_datetime, the pu_location_id and the mta_tax)')).toBe('city taxi trips (from the pickup time, the pickup zone and the MTA tax)');
  expect(plainWords('Extra is above 0 on weekday rides')).toBe('The extra surcharge is above 0 on weekday rides');
  expect(plainWords('days_to_delivery moved')).toBe('days to delivery moved');
});

test('payment types, kind filters and negative bands read in words', () => {
  expect(plainWords('Fraud rate by type: TRANSFER 0.77%; CASH_OUT 0.18%; DEBIT 0.00%; PAYMENT 0.00%.')).toBe('Fraud rate by type: transfer 0.77%; cash-out 0.18%; debit 0.00%; payment 0.00%.');
  expect(plainWords('Mean amount where kind = PRIJEM went up')).toBe('Mean amount where the type is money in went up');
  expect(plainWords('Then minus 100 to 1,000 at 1.04%.')).toBe('Then minus 1,000 to minus 100 at 1.04%.');
  expect(plainWords('Then minus 1,000 to minus 100 at 1.04%.')).toBe('Then minus 1,000 to minus 100 at 1.04%.');
  expect(plainWords('newbalance_orig, newbalance_dest')).toBe('sender balance after, receiver balance after');
  expect(plainWords('More oldbalance org; More oldbalance dest')).toBe('More sender balance before; More receiver balance before');
});

test('a check rule and a table named after its rows read in words', () => {
  expect(ruleWords("param_4 IS NOT NULL OR param_4 = ''")).toBe('Param 4 has a value or param 4 is blank.');
  expect(ruleWords('trip_distance >= 0 AND fare_amount <> 0')).toBe('Trip distance is at least 0 and fare is not 0.');
  expect(plainWords('Ideas on VYBER (cash withdrawal) and PRIJEM')).toBe('Ideas on cash withdrawal and money in');
  expect(plainWords('610 of 32,951 products in olist_products (1.9%) have no photos qty.')).toBe('610 of 32,951 products (1.9%) have no photo count.');
});
