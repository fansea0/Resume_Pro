import { useCallback, useEffect, useRef, useState, type FormEvent, type SVGProps } from 'react';
import {
  AGENT_SCOPES,
  createAgentKey,
  listAgentAudit,
  listAgentKeys,
  revokeAgentKey,
  type AgentAuditLog,
  type AgentKey,
  type AgentKeyId,
  type AgentScope,
} from '../api/agent';
import { ApiError } from '../api/client';

const SCOPE_LABELS: Record<AgentScope, string> = {
  'resume:read': '简历读取（resume:read）',
  'resume:write': '简历写入（resume:write）',
  'target_job:read': '目标岗位读取（target_job:read）',
  'target_job:write': '目标岗位写入（target_job:write）',
};

const STATUS_LABELS: Record<string, string> = {
  active: '启用中',
  revoked: '已吊销',
  expired: '已过期',
};

function Icon({ children, ...props }: SVGProps<SVGSVGElement>) {
  return (
    <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8" viewBox="0 0 24 24" {...props}>
      {children}
    </svg>
  );
}

function KeyIcon(props: SVGProps<SVGSVGElement>) {
  return <Icon {...props}><circle cx="8" cy="15" r="4" /><path d="m11 12 8-8m-3 3 2 2m-5 1 2 2" /></Icon>;
}

function RefreshIcon(props: SVGProps<SVGSVGElement>) {
  return <Icon {...props}><path d="M20 7v5h-5" /><path d="M4 17v-5h5" /><path d="M6.1 9a7 7 0 0 1 11.55-2.6L20 9M4 15l2.35 2.6A7 7 0 0 0 17.9 15" /></Icon>;
}

function CopyIcon(props: SVGProps<SVGSVGElement>) {
  return <Icon {...props}><rect height="12" rx="2" width="12" x="8" y="8" /><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" /></Icon>;
}

function RevokeIcon(props: SVGProps<SVGSVGElement>) {
  return <Icon {...props}><circle cx="12" cy="12" r="9" /><path d="m6 6 12 12" /></Icon>;
}

function formatDate(value: string | null, emptyLabel = '—') {
  if (!value) return emptyLabel;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return emptyLabel;
  return new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(date);
}

function statusLabel(status: string) {
  return STATUS_LABELS[status] ?? status;
}

function statusTone(status: string) {
  if (status === 'active') return 'active';
  if (status === 'revoked' || status === 'expired') return 'inactive';
  return 'unknown';
}

function parseMetadata(metadata: unknown) {
  if (typeof metadata !== 'string') return metadata;
  try {
    return JSON.parse(metadata) as unknown;
  } catch {
    return metadata;
  }
}

function metadataSummary(metadata: unknown) {
  const parsed = parseMetadata(metadata);
  if (parsed == null) return '无附加信息';
  if (Array.isArray(parsed)) return `${parsed.length} 项列表摘要`;
  if (typeof parsed === 'object') {
    const fields = Object.keys(parsed as Record<string, unknown>);
    if (fields.length === 0) return '空摘要';
    const visibleFields = fields.slice(0, 6).join('、');
    return `${fields.length} 个字段：${visibleFields}${fields.length > 6 ? '…' : ''}`;
  }
  return typeof parsed === 'string' ? '1 个文本字段' : '1 个标量字段';
}

function safeMetadataSummary(value: unknown) {
  if (typeof value !== 'string' || !value.trim()) return '';
  const summary = value.trim();
  if (/-----BEGIN(?: [A-Z0-9]+)* PRIVATE KEY-----|(?:^|[^A-Za-z0-9_-])(?:sk|rk)-[A-Za-z0-9_-]{20,}|(?:^|[^A-Za-z0-9_-])rpa_[0-9a-fA-F]{12}_[A-Za-z0-9_-]+/.test(summary)) return '';
  return summary.length > 500 ? `${summary.slice(0, 500)}…` : summary;
}

function auditSummaries(metadata: unknown) {
  const parsed = parseMetadata(metadata);
  if (parsed == null || typeof parsed !== 'object' || Array.isArray(parsed)) return [];
  const record = parsed as Record<string, unknown>;
  return [
    { label: '变更摘要', value: safeMetadataSummary(record.changeSummary) },
    { label: '来源摘要', value: safeMetadataSummary(record.sourceSummary) },
  ].filter((item) => item.value);
}

function errorMessage(error: unknown, fallback: string) {
  return error instanceof ApiError && error.message ? error.message : fallback;
}

interface OneTimeSecret {
  name: string;
  value: string;
}

export function AgentAccessPage() {
  const [keys, setKeys] = useState<AgentKey[]>([]);
  const [keysLoading, setKeysLoading] = useState(true);
  const [keysError, setKeysError] = useState('');
  const [auditItems, setAuditItems] = useState<AgentAuditLog[]>([]);
  const [auditLoading, setAuditLoading] = useState(true);
  const [auditError, setAuditError] = useState('');
  const [name, setName] = useState('');
  const [scopes, setScopes] = useState<AgentScope[]>([]);
  const [expiresAt, setExpiresAt] = useState('');
  const [formError, setFormError] = useState('');
  const [creating, setCreating] = useState(false);
  const [revokingId, setRevokingId] = useState<AgentKeyId | null>(null);
  const [actionError, setActionError] = useState('');
  const [oneTimeSecret, setOneTimeSecret] = useState<OneTimeSecret | null>(null);
  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'error'>('idle');
  const mounted = useRef(false);
  const keysRequestVersion = useRef(0);
  const auditRequestVersion = useRef(0);
  const secretHeadingRef = useRef<HTMLHeadingElement>(null);

  const loadKeys = useCallback(async () => {
    const version = ++keysRequestVersion.current;
    setKeysLoading(true);
    setKeysError('');
    try {
      const items = await listAgentKeys();
      if (mounted.current && version === keysRequestVersion.current) setKeys(items);
    } catch {
      if (mounted.current && version === keysRequestVersion.current) setKeysError('无法加载授权密钥，请稍后重试。');
    } finally {
      if (mounted.current && version === keysRequestVersion.current) setKeysLoading(false);
    }
  }, []);

  const loadAudit = useCallback(async () => {
    const version = ++auditRequestVersion.current;
    setAuditLoading(true);
    setAuditError('');
    try {
      const result = await listAgentAudit();
      if (mounted.current && version === auditRequestVersion.current) setAuditItems(result.items);
    } catch {
      if (mounted.current && version === auditRequestVersion.current) setAuditError('无法加载审计记录，请稍后重试。');
    } finally {
      if (mounted.current && version === auditRequestVersion.current) setAuditLoading(false);
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    void loadKeys();
    void loadAudit();
    return () => {
      mounted.current = false;
      keysRequestVersion.current += 1;
      auditRequestVersion.current += 1;
    };
  }, [loadAudit, loadKeys]);

  useEffect(() => {
    if (oneTimeSecret) secretHeadingRef.current?.focus();
  }, [oneTimeSecret]);

  const toggleScope = (scope: AgentScope) => {
    setScopes((current) => current.includes(scope) ? current.filter((item) => item !== scope) : [...current, scope]);
    if (formError) setFormError('');
  };

  const handleCreate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const normalizedName = name.trim();
    if (!normalizedName) {
      setFormError('请输入密钥名称。');
      return;
    }
    if (scopes.length === 0) {
      setFormError('请至少选择一个权限。');
      return;
    }

    let normalizedExpiresAt: string | undefined;
    if (expiresAt) {
      const expiry = new Date(expiresAt);
      if (Number.isNaN(expiry.getTime()) || expiry.getTime() <= Date.now()) {
        setFormError('过期时间必须晚于当前时间。');
        return;
      }
      normalizedExpiresAt = expiry.toISOString();
    }

    setCreating(true);
    setFormError('');
    setActionError('');
    try {
      const created = await createAgentKey({ name: normalizedName, scopes, expiresAt: normalizedExpiresAt });
      if (!mounted.current) return;
      const { secret, ...publicKey } = created;
      setKeys((current) => [publicKey, ...current]);
      setOneTimeSecret({ name: publicKey.name, value: secret });
      setCopyState('idle');
      setName('');
      setScopes([]);
      setExpiresAt('');
      void loadAudit();
    } catch (error) {
      if (mounted.current) setFormError(errorMessage(error, '创建密钥失败，请稍后重试。'));
    } finally {
      if (mounted.current) setCreating(false);
    }
  };

  const handleCopy = async () => {
    if (!oneTimeSecret) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(oneTimeSecret.value);
      } else {
        const textarea = document.createElement('textarea');
        textarea.value = oneTimeSecret.value;
        textarea.setAttribute('readonly', '');
        textarea.style.position = 'fixed';
        textarea.style.opacity = '0';
        document.body.appendChild(textarea);
        try {
          textarea.select();
          if (!document.execCommand('copy')) throw new Error('copy failed');
        } finally {
          textarea.remove();
        }
      }
      if (mounted.current) setCopyState('copied');
    } catch {
      if (mounted.current) setCopyState('error');
    }
  };

  const handleRevoke = async (key: AgentKey) => {
    if (revokingId !== null) return;
    const confirmed = window.confirm(`确定吊销“${key.name}”吗？吊销后使用该密钥的 Agent 将立即失去访问权限。`);
    if (!confirmed) return;

    setRevokingId(key.id);
    setActionError('');
    try {
      await revokeAgentKey(key.id);
      if (!mounted.current) return;
      setKeys((current) => current.map((item) => item.id === key.id ? { ...item, status: 'revoked' } : item));
      void loadAudit();
    } catch (error) {
      if (mounted.current) setActionError(errorMessage(error, '吊销密钥失败，请稍后重试。'));
    } finally {
      if (mounted.current) setRevokingId(null);
    }
  };

  return (
    <section aria-labelledby="agent-access-title" className="agent-access">
      <header className="agent-access__header">
        <div>
          <p className="agent-access__eyebrow">AGENT CREDENTIALS</p>
          <h2 id="agent-access-title">Agent 授权</h2>
          <p>创建最小权限密钥，并追踪 Agent 的访问记录。</p>
        </div>
        <div className="agent-access__header-mark" aria-hidden="true"><KeyIcon /></div>
      </header>

      {actionError && <p className="agent-access__error" role="alert">{actionError}</p>}

      <div className="agent-access__layout">
        <div className="agent-access__main">
          {oneTimeSecret && (
            <section aria-labelledby="agent-secret-title" className="agent-secret" role="region">
              <div className="agent-secret__heading">
                <div>
                  <p className="agent-secret__eyebrow">ONE-TIME SECRET</p>
                  <h3 id="agent-secret-title" ref={secretHeadingRef} tabIndex={-1}>密钥已创建</h3>
                </div>
                <button onClick={() => setOneTimeSecret(null)} type="button">我已保存，关闭</button>
              </div>
              <p className="agent-secret__warning" role="alert"><strong>仅显示一次</strong>：请立即复制并妥善保存。关闭或刷新页面后无法再次查看。</p>
              <code className="agent-secret__value">{oneTimeSecret.value}</code>
              <div className="agent-secret__actions">
                <button aria-label="复制密钥" onClick={() => void handleCopy()} title="复制完整密钥" type="button">
                  <CopyIcon />{copyState === 'copied' ? '已复制' : '复制密钥'}
                </button>
                <span aria-live="polite">{copyState === 'error' ? '复制失败，请手动选择密钥复制。' : oneTimeSecret.name}</span>
              </div>
            </section>
          )}

          <section aria-labelledby="agent-create-title" className="agent-panel agent-create">
            <div className="agent-panel__heading">
              <div>
                <p className="agent-panel__eyebrow">NEW CREDENTIAL</p>
                <h3 id="agent-create-title">创建密钥</h3>
              </div>
              <KeyIcon />
            </div>
            <form className="agent-create__form" noValidate onSubmit={(event) => void handleCreate(event)}>
              <label>
                <span>名称</span>
                <input
                  autoComplete="off"
                  disabled={creating}
                  maxLength={120}
                  onChange={(event) => { setName(event.target.value); if (formError) setFormError(''); }}
                  placeholder="例如：求职助手"
                  value={name}
                />
              </label>

              <fieldset disabled={creating}>
                <legend>权限</legend>
                <p id="agent-scopes-hint">至少选择一项权限。</p>
                <div className="agent-create__scopes">
                  {AGENT_SCOPES.map((scope) => (
                    <label key={scope}>
                      <input
                        checked={scopes.includes(scope)}
                        onChange={() => toggleScope(scope)}
                        type="checkbox"
                      />
                      <span>{SCOPE_LABELS[scope]}</span>
                    </label>
                  ))}
                </div>
              </fieldset>

              <label>
                <span>过期时间（可选）</span>
                <input
                  aria-describedby="agent-expiry-hint"
                  disabled={creating}
                  onChange={(event) => { setExpiresAt(event.target.value); if (formError) setFormError(''); }}
                  type="datetime-local"
                  value={expiresAt}
                />
                <small id="agent-expiry-hint">留空表示密钥永不过期。</small>
              </label>

              {formError && <p className="agent-create__error" role="alert">{formError}</p>}
              <div className="agent-create__actions">
                <button className="agent-button agent-button--primary" disabled={creating} type="submit">
                  <KeyIcon />{creating ? '正在创建…' : '创建密钥'}
                </button>
              </div>
            </form>
          </section>

          <section aria-labelledby="agent-keys-title" className="agent-panel agent-keys">
            <div className="agent-panel__heading">
              <div>
                <p className="agent-panel__eyebrow">CREDENTIALS</p>
                <h3 id="agent-keys-title">授权密钥 <span>{keys.length}</span></h3>
              </div>
              <button aria-label="刷新授权密钥" className="agent-icon-button" disabled={keysLoading} onClick={() => void loadKeys()} title="刷新授权密钥" type="button">
                <RefreshIcon />
              </button>
            </div>

            {keysLoading ? (
              <p aria-live="polite" className="agent-panel__status">正在加载授权密钥…</p>
            ) : keysError ? (
              <div className="agent-panel__error">
                <p role="alert">{keysError}</p>
                <button onClick={() => void loadKeys()} type="button">重试加载密钥</button>
              </div>
            ) : keys.length === 0 ? (
              <div className="agent-panel__empty">
                <strong>还没有授权密钥</strong>
                <span>创建密钥后，Agent 才能以限定权限访问简历和目标岗位。</span>
              </div>
            ) : (
              <ul aria-label="授权密钥列表" className="agent-keys__list">
                {keys.map((key) => {
                  const isRevoked = key.status === 'revoked';
                  return (
                    <li className="agent-key" key={key.id}>
                      <div className="agent-key__heading">
                        <div>
                          <h4>{key.name}</h4>
                          <code>{key.prefix}</code>
                        </div>
                        <span className={`agent-status agent-status--${statusTone(key.status)}`}>{statusLabel(key.status)}</span>
                      </div>
                      <ul aria-label={`${key.name} 权限`} className="agent-key__scopes">
                        {key.scopes.map((scope) => <li key={scope}>{scope}</li>)}
                      </ul>
                      <dl className="agent-key__metadata">
                        <div><dt>过期时间</dt><dd>{formatDate(key.expiresAt, '永不过期')}</dd></div>
                        <div><dt>最近使用</dt><dd>{formatDate(key.lastUsedAt, '从未使用')}</dd></div>
                        <div><dt>创建时间</dt><dd>{formatDate(key.createdAt)}</dd></div>
                      </dl>
                      <div className="agent-key__actions">
                        <button
                          aria-label={`吊销：${key.name}`}
                          className="agent-key__revoke"
                          disabled={isRevoked || revokingId !== null}
                          onClick={() => void handleRevoke(key)}
                          title={isRevoked ? '密钥已吊销' : `吊销：${key.name}`}
                          type="button"
                        >
                          <RevokeIcon />{revokingId === key.id ? '吊销中…' : '吊销'}
                        </button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </div>

        <section aria-labelledby="agent-audit-title" className="agent-panel agent-audit">
          <div className="agent-panel__heading">
            <div>
              <p className="agent-panel__eyebrow">ACCESS TRAIL</p>
              <h3 id="agent-audit-title">审计记录</h3>
            </div>
            <button aria-label="刷新审计记录" className="agent-icon-button" disabled={auditLoading} onClick={() => void loadAudit()} title="刷新审计记录" type="button">
              <RefreshIcon />
            </button>
          </div>
          <p className="agent-audit__description">仅展示最近 50 条记录；metadata 仅展示变更与来源摘要，不展示简历正文。</p>

          {auditLoading ? (
            <p aria-live="polite" className="agent-panel__status">正在加载审计记录…</p>
          ) : auditError ? (
            <div className="agent-panel__error">
              <p role="alert">{auditError}</p>
              <button onClick={() => void loadAudit()} type="button">重试加载审计</button>
            </div>
          ) : auditItems.length === 0 ? (
            <div className="agent-panel__empty agent-panel__empty--compact">
              <strong>暂无审计记录</strong>
              <span>Agent 使用密钥访问资源后，记录会出现在这里。</span>
            </div>
          ) : (
            <ol className="agent-audit__list">
              {auditItems.map((item) => (
                <li key={item.id}>
                  <div className="agent-audit__heading">
                    <code>{item.action}</code>
                    <span className={`agent-result ${item.result === 'success' ? 'agent-result--success' : ''}`}>{item.result}</span>
                  </div>
                  <dl>
                    <div><dt>资源</dt><dd>{item.resourceType}{item.resourceId ? ` · ${item.resourceId}` : ''}</dd></div>
                    <div><dt>request_id</dt><dd><code>{item.requestId || '—'}</code></dd></div>
                    <div><dt>时间</dt><dd><time dateTime={item.createdAt}>{formatDate(item.createdAt)}</time></dd></div>
                  </dl>
                  {auditSummaries(item.metadata).length > 0 ? (
                    <dl className="agent-audit__summaries">
                      {auditSummaries(item.metadata).map((summary) => (
                        <div key={summary.label}><dt>{summary.label}</dt><dd><code>{summary.value}</code></dd></div>
                      ))}
                    </dl>
                  ) : (
                    <p className="agent-audit__metadata"><span>metadata 摘要</span><code>{metadataSummary(item.metadata)}</code></p>
                  )}
                </li>
              ))}
            </ol>
          )}
        </section>
      </div>
    </section>
  );
}
