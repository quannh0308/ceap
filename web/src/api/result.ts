export interface ApiResult<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly code?: string) {
    super(message);
  }
}

export function readData<T>(result: ApiResult<T>): T {
  if (result.data === undefined) throw apiError(result);
  return result.data;
}

export function apiError(result: { error?: unknown; response: Response }): ApiError {
  const code = (result.error as { code?: string } | undefined)?.code;
  return new ApiError(describeError(result), result.response.status, code);
}

export function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404;
}

export function describeError(result: { error?: unknown; response: Response }): string {
  const error = result.error as { message?: string; code?: string } | undefined;
  return error?.message ?? error?.code ?? `request failed with ${result.response.status}`;
}
