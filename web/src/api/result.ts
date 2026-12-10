export interface ApiResult<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

export function readData<T>(result: ApiResult<T>): T {
  if (result.data === undefined) throw new Error(describeError(result));
  return result.data;
}

export function describeError(result: { error?: unknown; response: Response }): string {
  const error = result.error as { message?: string; code?: string } | undefined;
  return error?.message ?? error?.code ?? `request failed with ${result.response.status}`;
}
