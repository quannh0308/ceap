import createClient from 'openapi-fetch';
import type { paths } from './schema';

export type ApiClient = ReturnType<typeof createClient<paths>>;

type RenewToken = () => Promise<string | null>;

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
  const client = createClient<paths>({ baseUrl, fetch: fetchWithRetry(renewToken) });
  client.use({
    onRequest({ request }) {
      const token = readToken();
      if (token) request.headers.set('Authorization', `Bearer ${token}`);
      return request;
    },
  });
  return client;
}
