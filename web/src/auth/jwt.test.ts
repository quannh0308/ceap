import { computeRenewDelay, readExpiry } from './jwt';
import { makeJwt } from './fakes';

test('reads the expiry from the payload', () => {
  expect(readExpiry(makeJwt(1000))).toBe(1_000_000);
  expect(readExpiry('not-a-jwt')).toBeNull();
  expect(readExpiry(`a.${btoa('{}')}.c`)).toBeNull();
});

test('renews five minutes before expiry and never with a negative delay', () => {
  const exp = 10_000;
  expect(computeRenewDelay(makeJwt(exp), exp * 1000 - 6 * 60 * 1000)).toBe(60 * 1000);
  expect(computeRenewDelay(makeJwt(exp), exp * 1000)).toBe(0);
  expect(computeRenewDelay('x', 0)).toBeNull();
});
