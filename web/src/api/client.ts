import createClient from 'openapi-fetch';
import type { paths } from './schema';

export type ApiClient = ReturnType<typeof createClient<paths>>;

type RenewToken = () => Promise<string | null>;
type Send = (request: Request) => Promise<Response>;

export const MAX_IN_FLIGHT = 4;

export function limitRequests(send: Send, max: number): Send {
  let active = 0;
  const waiting: (() => void)[] = [];
  return async (request) => {
    if (active < max) active += 1;
    else await new Promise<void>((resolve) => waiting.push(resolve));
    try {
      return await send(request);
    } finally {
      const next = waiting.shift();
      if (next) next();
      else active -= 1;
    }
  };
}

function fetchWithRetry(renewToken: RenewToken): (request: Request) => Promise<Response> {
  return async (request) => {
    const retry = request.clone();
    const response = await fetch(request);
    if (response.status !== 401) return response;
    const token = await renewToken();
    if (!token) return response;
    retry.headers.set('Authorization', `Bearer ${token}`);
    return fetch(retry);
  };
}

export function createApiClient(baseUrl: string, readToken: () => string | null, renewToken: RenewToken = async () => null): ApiClient {
  const client = createClient<paths>({ baseUrl, fetch: limitRequests(fetchWithRetry(renewToken), MAX_IN_FLIGHT) });
  client.use({
    onRequest({ request }) {
      const token = readToken();
      if (token) request.headers.set('Authorization', `Bearer ${token}`);
      return request;
    },
  });
  return client;
}
