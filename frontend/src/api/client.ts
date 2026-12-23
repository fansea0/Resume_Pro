export class ApiError extends Error {
  /**
   * requestId 是后端在 5xx 响应里带的请求编号（X-Request-ID）。
   *
   * 服务端出错时用户只看到一句泛化文案，没有编号就没法定位到具体哪次请求、
   * 哪一步失败。把编号显示出来，用户报障时报这个编号即可在后端日志里查到。
   */
  constructor(
    message: string,
    public readonly status: number,
    public readonly requestId?: string,
    public readonly code?: number,
    public readonly retryAfter?: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

type UnauthorizedListener = () => void;
const unauthorizedListeners = new Set<UnauthorizedListener>();

export function onUnauthorized(listener: UnauthorizedListener) {
  unauthorizedListeners.add(listener);
  return () => unauthorizedListeners.delete(listener);
}

function isEnvelope(body: unknown): body is { code: number; msg: string; data: unknown } {
  return !!body && typeof body === 'object' && 'code' in body && typeof body.code === 'number'
    && 'msg' in body && typeof body.msg === 'string' && 'data' in body;
}

function readRetryAfter(data: unknown, header: string | null): number | undefined {
  if (data && typeof data === 'object' && 'retryAfter' in data) {
    const seconds = data.retryAfter;
    if (typeof seconds === 'number' && Number.isSafeInteger(seconds) && seconds > 0) return seconds;
  }
  if (!header) return undefined;
  const seconds = /^\d+$/.test(header) ? Number(header) : Math.ceil((Date.parse(header) - Date.now()) / 1000);
  return Number.isSafeInteger(seconds) && seconds > 0 ? seconds : undefined;
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (init?.body instanceof FormData) headers.delete('Content-Type');
  else if (!headers.has('Content-Type')) headers.set('Content-Type', 'application/json');

  const response = await fetch(path, { ...init, credentials: 'include', headers });
  if (response.status === 204) return undefined as T;
  if (response.status === 401) unauthorizedListeners.forEach((listener) => listener());

  const body = response.ok ? await response.json() : await response.json().catch(() => null);
  const envelope = isEnvelope(body) ? body : null;
  if (!response.ok || (envelope && envelope.code !== 0)) {
    const message = envelope?.msg || (typeof body?.error === 'string' ? body.error : '请求失败，请稍后重试。');
    const requestId = body?.request_id || response.headers.get('X-Request-ID') || undefined;
    const retryAfter = response.status === 429 ? readRetryAfter(envelope?.data, response.headers.get('Retry-After')) : undefined;
    throw new ApiError(message, response.status, requestId, envelope?.code, retryAfter);
  }
  return (envelope ? envelope.data : body) as T;
}
