import { screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('an object with no owner unit says No owner set, never the root unit', async () => {
  server.use(http.get(`${API}/objects/:kind/:id/owner`, ({ params }) => HttpResponse.json({
    kind: String(params.kind), id: String(params.id), unit: 'root', unitName: 'Example Group', unitPath: ['Example Group'], found: false,
  })));
  renderApp('/data/olist_orders/actions');
  expect(await screen.findByText('No owner set.')).toBeInTheDocument();
  expect(screen.queryByText(/Owned by/)).toBeNull();
});
