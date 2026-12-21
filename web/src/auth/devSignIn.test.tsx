import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { API, renderApp, server, useMockServer } from '../test/render';
import { fakePkceDeps } from './fakes';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API, seedDemoRuns(createDemoState()))));

function loginFetch(status: number, calls: { url: string; body: string }[]): typeof fetch {
  return async (url, init) => {
    calls.push({ url: String(url), body: String(init?.body) });
    const body = status === 200 ? { idToken: 'id-short', accessToken: 'a', refreshToken: 'r-short', expiresIn: 3600 } : { error: 'wrong user or password' };
    return new Response(JSON.stringify(body), { status });
  };
}

async function submit(user: string, password: string): Promise<void> {
  await userEvent.type(screen.getByLabelText('User'), user);
  await userEvent.type(screen.getByLabelText('Password'), password);
  await userEvent.click(screen.getByRole('button', { name: 'Sign in with password' }));
}

test('on dev the short pair signs in and keeps the refresh token', async () => {
  const calls: { url: string; body: string }[] = [];
  const deps = fakePkceDeps(loginFetch(200, calls));
  renderApp('/', { token: null, config: { stage: 'dev' }, deps });
  await submit('admin', 'admin');
  expect(await screen.findByRole('button', { name: 'Sign out' })).toBeInTheDocument();
  expect(calls).toEqual([{ url: `${API}/dev/login`, body: JSON.stringify({ username: 'admin', password: 'admin' }) }]);
  expect(deps.kept.get('ceap.refresh')).toBe('r-short');
});

test('a wrong pair stays on the welcome page with an alert', async () => {
  const deps = fakePkceDeps(loginFetch(401, []));
  renderApp('/', { token: null, config: { stage: 'dev' }, deps });
  await submit('admin', 'nope');
  expect(await screen.findByRole('alert')).toHaveTextContent('Wrong user or password');
  expect(deps.kept.size).toBe(0);
});

test.each([
  [429, 'Too many sign-ins, try again in a few seconds'],
  [503, 'Sign-in is busy or down for a moment, try again in a few seconds'],
  [403, 'Sign-in did not work (error 403), try again'],
])('a %s failure shows a plain line', async (status, words) => {
  renderApp('/', { token: null, config: { stage: 'dev' }, deps: fakePkceDeps(loginFetch(status, [])) });
  await submit('admin', 'admin');
  expect(await screen.findByRole('alert')).toHaveTextContent(words);
  expect(screen.getByRole('alert')).not.toHaveTextContent(/sign-in \d/);
});

test.each(['test', 'prod'])('the %s stage shows no password form', (stage) => {
  renderApp('/', { token: null, config: { stage } });
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  expect(screen.queryByRole('form', { name: 'Dev sign-in' })).not.toBeInTheDocument();
});

test('the dev demo shows no password form', () => {
  renderApp('/', { token: null, config: { stage: 'dev', demo: true } });
  expect(screen.queryByRole('form', { name: 'Dev sign-in' })).not.toBeInTheDocument();
});
