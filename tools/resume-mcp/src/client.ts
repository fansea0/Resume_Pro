import { randomUUID } from 'node:crypto';
import type { CreateResumeInput, CreateTargetJobInput, UpdateResumeInput, UpdateTargetJobInput } from './schemas.js';

const DEFAULT_BASE_URL = 'http://127.0.0.1:8080';
const MAX_ATTEMPTS = 3;
const REQUEST_TIMEOUT_MS = 30_000;
const RETRYABLE_STATUSES = new Set([408, 425, 429, 500, 502, 503, 504]);

type HttpMethod = 'GET' | 'POST' | 'PUT';

export class ResumeAgentApiError extends Error {
  readonly status?: number;
  readonly backendError?: string;
  readonly responseBody?: unknown;

  constructor(message: string, options: { status?: number; backendError?: string; responseBody?: unknown } = {}) {
    super(message);
    this.name = 'ResumeAgentApiError';
    this.status = options.status;
    this.backendError = options.backendError;
    this.responseBody = options.responseBody;
  }

  toJSON() {
    return {
      error: this.backendError ?? this.message,
      message: this.message,
      ...(this.status === undefined ? {} : { status: this.status }),
      ...(this.responseBody === undefined ? {} : { responseBody: this.responseBody }),
    };
  }
}

function parseResponseBody(text: string): unknown {
  if (text === '') return undefined;
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return text;
  }
}

function backendErrorFrom(body: unknown, fallback: string): string {
  if (typeof body === 'object' && body !== null && 'error' in body) {
    const value = (body as { error?: unknown }).error;
    if (typeof value === 'string' && value !== '') return value;
  }
  return fallback;
}

function retryDelayMs(response: Response, attempt: number): number {
  const retryAfter = response.headers.get('retry-after');
  if (retryAfter) {
    const seconds = Number(retryAfter);
    if (Number.isFinite(seconds) && seconds >= 0) return Math.min(seconds * 1_000, 5_000);
    const date = Date.parse(retryAfter);
    if (Number.isFinite(date)) return Math.min(Math.max(date - Date.now(), 0), 5_000);
  }
  return 100 * (2 ** attempt);
}

function logRequestFailure(path: string, status: number | undefined, attempt: number, willRetry: boolean): void {
  console.error(JSON.stringify({
    event: 'resume-mcp.request_failed',
    path,
    ...(status === undefined ? {} : { status }),
    attempt: attempt + 1,
    willRetry,
  }));
}

export class ResumeAgentClient {
  private readonly baseUrl: string;
  private readonly apiKey: string;

  constructor(options: { baseUrl?: string; apiKey: string }) {
    const baseUrl = (options.baseUrl ?? process.env.RESUME_AGENT_BASE_URL ?? DEFAULT_BASE_URL).replace(/\/+$/, '');
    let parsed: URL;
    try {
      parsed = new URL(baseUrl);
    } catch {
      throw new Error('RESUME_AGENT_BASE_URL must be a valid HTTP(S) URL');
    }
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      throw new Error('RESUME_AGENT_BASE_URL must use HTTP or HTTPS');
    }
    if (!options.apiKey.trim()) throw new Error('RESUME_AGENT_API_KEY is required');
    this.baseUrl = baseUrl;
    this.apiKey = options.apiKey;
  }

  listResumes(): Promise<unknown> {
    return this.request('/api/v1/agent/resumes', { method: 'GET' });
  }

  getResume(id: number): Promise<unknown> {
    return this.request(`/api/v1/agent/resumes/${id}`, { method: 'GET' });
  }

  createResume(input: CreateResumeInput): Promise<unknown> {
    return this.request('/api/v1/agent/resumes', {
      method: 'POST',
      body: {
        title: input.title,
        templateId: input.templateId,
        content: input.content,
        changeSummary: input.changeSummary,
        sourceSummary: input.sourceSummary,
      },
    });
  }

  updateResume(input: UpdateResumeInput): Promise<unknown> {
    return this.request(`/api/v1/agent/resumes/${input.id}`, {
      method: 'PUT',
      body: {
        title: input.title,
        templateId: input.templateId,
        content: input.content,
        expectedUpdatedAt: input.expectedUpdatedAt,
        changeSummary: input.changeSummary,
        sourceSummary: input.sourceSummary,
      },
    });
  }

  listTargetJobs(): Promise<unknown> {
    return this.request('/api/v1/agent/target-jobs', { method: 'GET' });
  }

  createTargetJob(input: CreateTargetJobInput): Promise<unknown> {
    return this.request('/api/v1/agent/target-jobs', {
      method: 'POST',
      body: {
        company: input.company,
        position: input.position,
        requirements: input.requirements,
        changeSummary: input.changeSummary,
        sourceSummary: input.sourceSummary,
      },
    });
  }

  updateTargetJob(input: UpdateTargetJobInput): Promise<unknown> {
    return this.request(`/api/v1/agent/target-jobs/${input.id}`, {
      method: 'PUT',
      body: {
        company: input.company,
        position: input.position,
        requirements: input.requirements,
        expectedUpdatedAt: input.expectedUpdatedAt,
        changeSummary: input.changeSummary,
        sourceSummary: input.sourceSummary,
      },
    });
  }

  private async request(path: string, options: { method: HttpMethod; body?: unknown }): Promise<unknown> {
    const idempotencyKey = options.method === 'POST' || options.method === 'PUT' ? randomUUID() : undefined;

    for (let attempt = 0; attempt < MAX_ATTEMPTS; attempt += 1) {
      let response: Response;
      let responseBody: unknown;
      try {
        response = await fetch(`${this.baseUrl}${path}`, {
          method: options.method,
          headers: {
            Accept: 'application/json',
            Authorization: `Bearer ${this.apiKey}`,
            ...(options.body === undefined ? {} : { 'Content-Type': 'application/json' }),
            ...(idempotencyKey === undefined ? {} : { 'Idempotency-Key': idempotencyKey }),
          },
          ...(options.body === undefined ? {} : { body: JSON.stringify(options.body) }),
          signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
        });
        responseBody = parseResponseBody(await response.text());
      } catch (error) {
        const willRetry = attempt + 1 < MAX_ATTEMPTS;
        logRequestFailure(path, undefined, attempt, willRetry);
        if (!willRetry) {
          const detail = error instanceof Error ? error.message : 'unknown network error';
          throw new ResumeAgentApiError(`Resume Agent network request failed: ${detail}`);
        }
        await new Promise((resolve) => setTimeout(resolve, 100 * (2 ** attempt)));
        continue;
      }

      if (response.ok) return responseBody;

      const backendError = backendErrorFrom(responseBody, response.statusText || 'Resume Agent request failed');
      const willRetry = RETRYABLE_STATUSES.has(response.status) && attempt + 1 < MAX_ATTEMPTS;
      logRequestFailure(path, response.status, attempt, willRetry);
      if (!willRetry) {
        throw new ResumeAgentApiError(`Resume Agent request failed: ${backendError}`, {
          status: response.status,
          backendError,
          responseBody,
        });
      }
      await new Promise((resolve) => setTimeout(resolve, retryDelayMs(response, attempt)));
    }

    throw new ResumeAgentApiError('Resume Agent request failed after retries');
  }
}
