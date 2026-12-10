import { render, screen } from '@testing-library/react';
import { SessionProvider, useSession } from './session';
import { fakePkceDeps } from './fakes';
import { testConfig } from '../test/render';

function ShowToken() {
  const { idToken, error } = useSession();
  return <p>{error ?? idToken ?? 'none'}</p>;
}

afterEach(() => window.history.replaceState(null, '', '/'));

test('the callback page exchanges the code and keeps the token in memory', async () => {
  const deps = fakePkceDeps(async () => new Response(JSON.stringify({ id_token: 'id-1', access_token: 'a' })));
  deps.stored.set('ceap.pkce.verifier', 'v');
  deps.stored.set('ceap.pkce.state', 's');
  window.history.replaceState(null, '', '/callback?code=c&state=s');
  render(<SessionProvider config={testConfig} deps={deps}><ShowToken /></SessionProvider>);
  expect(await screen.findByText('id-1')).toBeInTheDocument();
  expect(window.location.pathname).toBe('/');
  expect(window.localStorage.length).toBe(0);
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
