import { buildLogoutUrl, encodeBase64Url, finishPkceSignIn, refreshTokens, revokeToken, startPkceSignIn, browserPkceDeps } from './pkce';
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

test('browser deps keep the refresh token in local storage', () => {
  expect(browserPkceDeps().persistent).toBe(window.localStorage);
});

test('refresh sends the refresh grant and returns the new tokens', async () => {
  let sent = '';
  const fetchFn: typeof fetch = async (_url, init) => {
    sent = String(init?.body);
    return new Response(JSON.stringify({ id_token: 'id2', access_token: 'ac2' }));
  };
  expect(await refreshTokens(cfg, 'r1', fetchFn)).toEqual({ idToken: 'id2', accessToken: 'ac2', refreshToken: undefined });
  expect(sent).toContain('grant_type=refresh_token');
  expect(sent).toContain('refresh_token=r1');
  await expect(refreshTokens(cfg, 'r1', async () => new Response('no', { status: 400 }))).rejects.toThrow('refresh 400');
});

test('revoke posts the token to the revoke endpoint', async () => {
  let target = '';
  await revokeToken(cfg, 'r1', async (url) => {
    target = String(url);
    return new Response('');
  });
  expect(target).toBe('https://auth.test/oauth2/revoke');
  await expect(revokeToken(cfg, 'r1', async () => new Response('', { status: 400 }))).rejects.toThrow('revoke 400');
});

test('the logout link returns to the web origin', () => {
  const url = new URL(buildLogoutUrl(cfg));
  expect(url.pathname).toBe('/logout');
  expect(url.searchParams.get('logout_uri')).toBe('https://web.test/');
  expect(url.searchParams.get('client_id')).toBe('c1');
});
