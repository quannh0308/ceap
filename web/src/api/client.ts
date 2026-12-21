import createClient from 'openapi-fetch';
import type { paths } from './schema';

export type ApiClient = ReturnType<typeof createClient<paths>>;

type RenewToken = () => Promise<string | null>;
type Send = (request: Request) => Promise<Response>;

export const MAX_IN_FLIGHT = 4;

const FAN_OUT = /\/(datasets\/[^/]+\/(insights|needs)|families\/[^/]+\/pipeline)$/;

export function isFanOut(request: Request): boolean {
  return FAN_OUT.test(new URL(request.url).pathname);
}

export function limitRequests(send: Send, max: number, low: (request: Request) => boolean = () => false): Send {
  let active = 0;
  let activeLow = 0;
  const waiting: (() => void)[] = [];
  const waitingLow: (() => void)[] = [];
  const pump = () => {
    while (active < max) {
      const next = waiting.shift() ?? (activeLow < max - 1 ? waitingLow.shift() : undefined);
      if (!next) return;
      next();
    }
  };
  return async (request) => {
    const isLow = low(request);
    await new Promise<void>((resolve) => {
      const start = () => { active += 1; if (isLow) activeLow += 1; resolve(); };
      (isLow ? waitingLow : waiting).push(start);
      pump();
    });
    try {
      return await send(request);
    } finally {
      active -= 1;
      if (isLow) activeLow -= 1;
      pump();
    }
  };
}

export const BUSY_RETRY_MS = 800;

async function fetchOnceMore(request: Request): Promise<Response> {
  const again = request.method === 'GET' ? request.clone() : undefined;
  const response = await fetch(request);
  if (response.status !== 503 || !again) return response;
  await new Promise((resolve) => setTimeout(resolve, BUSY_RETRY_MS));
  return fetch(again);
}

function fetchWithRetry(renewToken: RenewToken): (request: Request) => Promise<Response> {
  return async (request) => {
    const retry = request.clone();
    const response = await fetchOnceMore(request);
    if (response.status !== 401) return response;
    const token = await renewToken();
    if (!token) return response;
    retry.headers.set('Authorization', `Bearer ${token}`);
    return fetch(retry);
  };
}

export function createApiClient(baseUrl: string, readToken: () => string | null, renewToken: RenewToken = async () => null): ApiClient {
  const client = createClient<paths>({ baseUrl, fetch: limitRequests(fetchWithRetry(renewToken), MAX_IN_FLIGHT, isFanOut) });
  client.use({
    onRequest({ request }) {
      const token = readToken();
      if (token) request.headers.set('Authorization', `Bearer ${token}`);
      return request;
    },
  });
  return client;
}
