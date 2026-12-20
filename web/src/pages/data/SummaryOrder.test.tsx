import { screen } from '@testing-library/react';
import { delay, http, HttpResponse } from 'msw';
import fixture from '../../test/fixtures/nyc_yellow.json';
import nycBrief from '../../test/fixtures/written-brief/nyc_yellow.json';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { familyOf } from './Summary';

useMockServer();

test('the brief shows before the home answers, and the cards under it wait for the home', async () => {
  const routes = fixture.routes as Record<string, unknown>;
  server.use(
    http.get(`${API}/datasets/nyc_yellow/home`, async () => { await delay('infinite'); return HttpResponse.json({}); }),
    http.get(`${API}/families/nyc_yellow/written-brief`, () => HttpResponse.json(nycBrief as Record<string, unknown>)),
    ...Object.entries(routes).filter(([path]) => !path.endsWith('/home')).map(([path, body]) => http.get(`${API}${path}`, () => HttpResponse.json(body as Record<string, unknown>))),
    http.get(`${API}/*`, () => HttpResponse.json({ code: 'not_found', message: 'not in the fixture', details: [] }, { status: 404 })),
  );
  renderApp('/data/nyc_yellow');
  expect(await screen.findByRole('region', { name: "CEAP's brief" })).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Data quality' })).toBeNull();
  expect(screen.getByLabelText('Loading the summary')).toBeInTheDocument();
});

test('a dataset names its family from the data list, a single table its own id', () => {
  const items = [{ id: 'fin_trans', family: { id: 'fin_account' } }, { id: 'nyc_yellow' }];
  expect(familyOf(items, 'fin_trans')).toBe('fin_account');
  expect(familyOf(items, 'nyc_yellow')).toBe('nyc_yellow');
  expect(familyOf(undefined, 'nyc_yellow')).toBe('');
});
