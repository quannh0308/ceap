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

test('spec milestone numbers never reach the owner', () => {
  expect(plainWords('learned on accounts in milestone 39b')).toBe('CEAP does not learn this on accounts yet');
  expect(plainWords('Learned on subscribers in milestone 39b')).toBe('CEAP does not learn this on subscribers yet');
  expect(plainWords('Planned for milestone 39b')).toBe('Not built yet');
  expect(plainWords('reads drift from milestone 40b')).toBe('reads drift later');
  for (const text of ['learned on accounts in milestone 39b', 'Planned for milestone 39b', 'see milestone 42', 'the forecast (milestone 41c)']) {
    expect(plainWords(text)).not.toMatch(/milestone\s*\d/i);
  }
});

test('walk-6 polish: one month, repeated year, hours, template ids and short names', () => {
  expect(plainWords('11,175,629 logs, Nov 2008 to Nov 2008.')).toBe('11,175,629 logs, in Nov 2008.');
  expect(plainWords('Written for Noaa 2023 2023 version 2, 20 Dec 23:01 UTC.')).toBe('Written for NOAA 2023 version 2, 20 Dec 23:01 UTC.');
  expect(plainWords('Late night rows where hour >= 22 went up')).toBe('Late night rows from 22:00 on went up');
  expect(plainWords('By log template, 40 values: t1 15.4% (1,723,232), t3 15.4% (1,719,741)')).toBe('By log template, 40 values: template t1 15.4% (1,723,232), template t3 15.4% (1,719,741)');
  expect(plainWords('Fhv trips and Noaa 2023')).toBe('FHV trips and NOAA 2023');
  expect(plainWords('Sep 2016 to Oct 2018')).toBe('Sep 2016 to Oct 2018');
});
