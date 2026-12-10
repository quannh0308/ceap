import { encodeBase64Url, finishPkceSignIn, startPkceSignIn, browserPkceDeps } from './pkce';
import { fakePkceDeps } from './fakes';

const cfg = { clientId: 'c1', hostedUiDomain: 'https://auth.test', redirectUri: 'https://web.test/callback' };

test('encodes base64url without padding', () => {
  expect(encodeBase64Url(new Uint8Array([251, 255, 191]))).toBe('-_-_');
  expect(encodeBase64Url(new Uint8Array([1]))).toBe('AQ');
});

test('start stores the verifier and sends the S256 challenge', async () => {
  const deps = fakePkceDeps();
  await startPkceSignIn(cfg, deps);
  const url = new URL(deps.navigated[0]);
  expect(url.pathname).toBe('/oauth2/authorize');
  expect(url.searchParams.get('code_challenge_method')).toBe('S256');
  expect(url.searchParams.get('client_id')).toBe('c1');
  expect(url.searchParams.get('code_challenge')).not.toBe(deps.stored.get('ceap.pkce.verifier'));
  expect(url.searchParams.get('state')).toBe(deps.stored.get('ceap.pkce.state'));
});

test('finish exchanges the code with the verifier and clears storage', async () => {
  let sent = '';
  const deps = fakePkceDeps(async (_url, init) => {
    sent = String(init?.body);
    return new Response(JSON.stringify({ id_token: 'id', access_token: 'ac' }), { status: 200 });
  });
  await startPkceSignIn(cfg, deps);
  const state = deps.stored.get('ceap.pkce.state');
  const tokens = await finishPkceSignIn(cfg, new URL(`https://web.test/callback?code=abc&state=${state}`), deps);
  expect(tokens).toEqual({ idToken: 'id', accessToken: 'ac', refreshToken: undefined });
  expect(sent).toContain('code_verifier=');
  expect(sent).toContain('code=abc');
  expect(deps.stored.size).toBe(0);
});

test('finish refuses a wrong state', async () => {
  const deps = fakePkceDeps();
  await startPkceSignIn(cfg, deps);
  await expect(finishPkceSignIn(cfg, new URL('https://web.test/callback?code=abc&state=bad'), deps)).rejects.toThrow('state');
});

test('finish refuses a missing code', async () => {
  await expect(finishPkceSignIn(cfg, new URL('https://web.test/callback'), fakePkceDeps())).rejects.toThrow('missing');
});

test('finish reports a failed token exchange', async () => {
  const deps = fakePkceDeps(async () => new Response('no', { status: 400 }));
  await startPkceSignIn(cfg, deps);
  const state = deps.stored.get('ceap.pkce.state');
  await expect(finishPkceSignIn(cfg, new URL(`https://web.test/callback?code=a&state=${state}`), deps)).rejects.toThrow('400');
});

test('browser deps keep the verifier in session storage, never local storage', async () => {
  const deps = browserPkceDeps();
  expect(deps.storage).toBe(window.sessionStorage);
  expect(deps.randomBytes(4)).toHaveLength(4);
});
