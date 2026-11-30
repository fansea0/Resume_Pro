import { apiFetch } from './client';

export const AGENT_SCOPES = [
  'resume:read',
  'resume:write',
  'target_job:read',
  'target_job:write',
] as const;

export type AgentScope = typeof AGENT_SCOPES[number];
export type AgentKeyId = string | number;

export interface AgentKey {
  id: AgentKeyId;
  name: string;
  prefix: string;
  scopes: AgentScope[];
  status: string;
  expiresAt: string | null;
  lastUsedAt: string | null;
  createdAt: string;
}

export interface CreateAgentKeyInput {
  name: string;
  scopes: AgentScope[];
  expiresAt?: string;
}

export interface CreatedAgentKey extends AgentKey {
  secret: string;
}

export interface AgentAuditLog {
  id: AgentKeyId;
  action: string;
  resourceType: string;
  resourceId: string | null;
  result: string;
  requestId: string;
  metadata: unknown;
  createdAt: string;
}

export function listAgentKeys(): Promise<AgentKey[]> {
  return apiFetch<AgentKey[]>('/api/agent/keys', { method: 'GET' });
}

export function createAgentKey(input: CreateAgentKeyInput): Promise<CreatedAgentKey> {
  return apiFetch<CreatedAgentKey>('/api/agent/keys', {
    method: 'POST',
    body: JSON.stringify(input),
  });
}

export function revokeAgentKey(id: AgentKeyId): Promise<void> {
  return apiFetch<void>(`/api/agent/keys/${encodeURIComponent(String(id))}`, { method: 'DELETE' });
}

export function listAgentAudit(): Promise<{ items: AgentAuditLog[] }> {
  return apiFetch<{ items: AgentAuditLog[] }>('/api/agent/audit?limit=50', { method: 'GET' });
}
