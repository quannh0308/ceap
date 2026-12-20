import { act, render, screen } from '@testing-library/react';
import { SessionProvider, useSession } from './session';
import { fakePkceDeps, makeJwt } from './fakes';
import { testConfig } from '../test/render';

function ShowToken() {
  const { idToken, error, restoring, signOut } = useSession();
  if (restoring) return <p>restoring</p>;
  return <button onClick={signOut}>{error ?? idToken ?? 'none'}</button>;
}

function tokenResponse(idToken: string, refreshToken?: string): Response {
  return new Response(JSON.stringify({ id_token: idToken, access_token: 'a', refresh_token: refreshToken }));
}

afterEach(() => window.history.replaceState(null, '', '/'));

test('the callback page exchanges the code and keeps the refresh token and this tab\'s id token', async () => {
  const deps = fakePkceDeps(async () => tokenResponse('id-1', 'r-1'));
  deps.stored.set('ceap.pkce.verifier', 'v');
  deps.stored.set('ceap.pkce.state', 's');
  window.history.replaceState(null, '', '/callback?code=c&state=s');
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(await screen.findByText('id-1')).toBeInTheDocument();
  expect(window.location.pathname).toBe('/');
  expect([...deps.kept.entries()]).toEqual([['ceap.refresh', 'r-1']]);
  expect([...deps.stored.entries()]).toEqual([['ceap.id', 'id-1']]);
  expect(window.localStorage.length + window.sessionStorage.length).toBe(0);
});

test('a stored refresh token signs the user in on load', async () => {
  const bodies: string[] = [];
  const deps = fakePkceDeps(async (_url, init) => {
    bodies.push(String(init?.body));
    return tokenResponse('id-restored');
  });
  deps.kept.set('ceap.refresh', 'r-1');
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(screen.getByText('restoring')).toBeInTheDocument();
  expect(await screen.findByText('id-restored')).toBeInTheDocument();
  expect(bodies).toHaveLength(1);
  expect(deps.kept.get('ceap.refresh')).toBe('r-1');
});

test('a kept id token with time left is used on load without a refresh', async () => {
  const later = makeJwt(Math.ceil((Date.now() + 30 * 60 * 1000) / 1000));
  const bodies: string[] = [];
  const deps = fakePkceDeps(async (_url, init) => {
    bodies.push(String(init?.body));
    return tokenResponse('id-restored');
  });
  deps.kept.set('ceap.refresh', 'r-1');
  deps.stored.set('ceap.id', later);
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(screen.getByText(later)).toBeInTheDocument();
  expect(bodies).toHaveLength(0);
});

test('a kept id token close to expiry is refreshed on load', async () => {
  const deps = fakePkceDeps(async () => tokenResponse('id-restored'));
  deps.kept.set('ceap.refresh', 'r-1');
  deps.stored.set('ceap.id', makeJwt(Math.ceil((Date.now() + 60 * 1000) / 1000)));
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(screen.getByText('restoring')).toBeInTheDocument();
  expect(await screen.findByText('id-restored')).toBeInTheDocument();
  expect(deps.stored.get('ceap.id')).toBe('id-restored');
});

test('a failed restore clears the stored token and shows the sign in screen', async () => {
  const deps = fakePkceDeps(async () => new Response('no', { status: 400 }));
  deps.kept.set('ceap.refresh', 'r-1');
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(await screen.findByText('none')).toBeInTheDocument();
  expect(deps.kept.size).toBe(0);
  expect(deps.stored.size).toBe(0);
});

test('the id token is renewed before it expires', async () => {
  const soon = Math.ceil((Date.now() + 5 * 60 * 1000 + 50) / 1000);
  const issued = [makeJwt(soon), 'id-renewed'];
  const deps = fakePkceDeps(async () => tokenResponse(issued.shift() ?? 'extra'));
  deps.kept.set('ceap.refresh', 'r-1');
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(await screen.findByText('id-renewed', undefined, { timeout: 3000 })).toBeInTheDocument();
});

test('sign out revokes the refresh token, clears storage and ends the hosted session', async () => {
  const calls: string[] = [];
  const deps = fakePkceDeps(async (url) => {
    calls.push(String(url));
    return new Response('');
  });
  deps.kept.set('ceap.refresh', 'r-1');
  render(<SessionProvider config={testConfig} deps={deps} initialToken="id-1"><ShowToken /></SessionProvider>);
  await act(async () => screen.getByText('id-1').click());
  expect(await screen.findByText('none')).toBeInTheDocument();
  expect(calls).toEqual(['https://auth.test/oauth2/revoke']);
  expect(deps.kept.size).toBe(0);
  expect(deps.stored.size).toBe(0);
  expect(deps.navigated[0]).toMatch(/^https:\/\/auth\.test\/logout\?/);
});

test('a failed callback shows the error', async () => {
  window.history.replaceState(null, '', '/callback?code=c&state=s');
  render(<SessionProvider config={testConfig} deps={fakePkceDeps()}><ShowToken /></SessionProvider>);
  expect(await screen.findByText(/missing code or verifier/)).toBeInTheDocument();
});

test('useSession needs a provider', () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  expect(() => render(<ShowToken />)).toThrow('SessionProvider');
});
