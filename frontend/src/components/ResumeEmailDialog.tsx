import { useEffect, useId, useRef, useState, type FormEvent, type RefObject } from 'react';
import { ApiError } from '../api/client';
import { deleteMailTemplate, listMailTemplates, saveMailTemplate, type MailCopy, type MailTemplate, confirmVerificationCode, getMailSettings, saveMailSettings, sendResumeEmail, sendVerificationCode, type MailSettings, type ResumeEmailResult } from '../api/mail';
import { roleTemplates } from '../utils/mailTemplates';
import type { ResumeDocument } from '../types/resume';
import { exportResumePdf, resumePdfFilename } from '../utils/exportResumePdf';
import type { ResumePreviewHandle } from './ResumePreview';

interface ResumeEmailDialogProps {
  resume: { id: number; document: ResumeDocument };
  previewRef?: RefObject<ResumePreviewHandle>;
  open: boolean;
  onClose: () => void;
  onSent: (result: ResumeEmailResult) => void;
}

const MAX_PDF_BYTES = 10 * 1024 * 1024;
const VERIFICATION_COOLDOWN_FALLBACK = 60;
const SMTP_SEND_FAILED = 50201;
const ATTEMPT_STORAGE_PREFIX = 'resumepro:mail-attempt:v1:';

type DefaultTemplate = Pick<MailSettings, 'defaultSubject' | 'defaultIntro' | 'defaultSignature'>;

function copyFields({ subject, intro, signature }: MailCopy): MailCopy {
  return { subject, intro, signature };
}

function defaultCopy(settings: MailSettings): MailCopy {
  return { subject: settings.defaultSubject, intro: settings.defaultIntro, signature: settings.defaultSignature };
}

async function emailAttemptStorageKey(values: unknown[]) {
  const snapshot = JSON.stringify(values, (_key, value) => {
    if (!value || typeof value !== 'object' || Array.isArray(value)) return value;
    return Object.fromEntries(Object.keys(value).sort().map((key) => [key, value[key]]));
  });
  const digest = await window.crypto.subtle.digest('SHA-256', new TextEncoder().encode(snapshot));
  const fingerprint = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('');
  return ATTEMPT_STORAGE_PREFIX + fingerprint;
}

function getAttemptKey(storageKey: string) {
  try {
    const storage = window.sessionStorage;
    const key = storage.getItem(storageKey) || window.crypto.randomUUID();
    storage.setItem(storageKey, key);
    return storage.getItem(storageKey) === key ? key : undefined;
  } catch {
    return undefined;
  }
}

function clearAttemptKey(storageKey: string) {
  try { window.sessionStorage.removeItem(storageKey); } catch { /* 会话存储不可用。 */ }
}

const touchTarget = { minHeight: '2.75rem' };

export function ResumeEmailDialog({ open, ...props }: ResumeEmailDialogProps) {
  const retryUntil = useRef(0);
  return open ? <EmailForm key={props.resume.id} {...props} retryUntil={retryUntil} /> : null;
}

function EmailForm({ resume, previewRef, onClose, onSent, retryUntil }: Omit<ResumeEmailDialogProps, 'open'> & { retryUntil: { current: number } }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const senderInput = useRef<HTMLInputElement>(null);
  const lock = useRef(false);
  const activeResume = useRef(resume);
  activeResume.current = resume;
  const headingId = useId();
  const [settings, setSettings] = useState<MailSettings>();
  const [senderEmail, setSenderEmail] = useState('');
  const [changingSender, setChangingSender] = useState(false);
  const [defaultDraft, setDefaultDraft] = useState<DefaultTemplate>();
  const [code, setCode] = useState('');
  const [form, setForm] = useState({ recipientEmail: '', subject: '', intro: '', signature: '' });
  const [templates, setTemplates] = useState<MailTemplate[]>([]);
  const [selected, setSelected] = useState('');
  const [templateName, setTemplateName] = useState<string>();
  const [presets] = useState(() => roleTemplates(resume.document));
  const currentTemplates = templates.filter((item) => item.resumeId === resume.id);
  const selectedTemplate = currentTemplates.find((item) => selected === `saved:${item.id}`);
  const [busy, setBusy] = useState<'code' | 'verify' | 'delivery' | 'settings' | 'template'>();
  const [retryIn, setRetryIn] = useState(() => Math.max(0, Math.ceil((retryUntil.current - Date.now()) / 1000)));
  const [error, setError] = useState<{ message: string; requestId?: string }>();
  const [notice, setNotice] = useState('');
  const [result, setResult] = useState<ResumeEmailResult>();
  const verified = settings?.senderVerified === true && !changingSender;
  const senderChanged = senderEmail.trim().toLowerCase() !== settings?.senderEmail;
  const canRequestCode = !verified && (!changingSender || senderChanged);
  const attachmentName = resumePdfFilename(resume.document.title);

  useEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => node.close();
  }, []);

  useEffect(() => {
    let active = true;
    Promise.all([getMailSettings(), listMailTemplates().catch(() => null)]).then(([value, items]) => {
      if (!active) return;
      setSettings(value);
      setSenderEmail(value.senderEmail);
      setTemplates(items ?? []);
      if (!items) setError({ message: '个人模板加载失败，暂用推荐文案，请核对后再投递。' });
      const saved = items?.find((item) => item.resumeId === resume.id);
      const initial = saved ?? presets[0] ?? defaultCopy(value);
      setSelected(saved ? `saved:${saved.id}` : presets[0]?.name ?? 'default');
      setForm({ recipientEmail: '', ...copyFields(initial) });
    }).catch((err: unknown) => {
      if (active) setError(mailError(err, '无法加载邮箱设置，请关闭弹窗后重试。'));
    });
    return () => { active = false; };
  }, []);

  const coolingDown = retryIn > 0;
  useEffect(() => {
    if (!coolingDown) return;
    const timer = window.setInterval(() => setRetryIn(Math.max(0, Math.ceil((retryUntil.current - Date.now()) / 1000))), 1000);
    return () => window.clearInterval(timer);
  }, [coolingDown, retryUntil]);

  function run(action: NonNullable<typeof busy>, operation: () => Promise<void>, fallback: string) {
    if (lock.current) return;
    lock.current = true;
    setBusy(action);
    setError(undefined);
    setNotice('');
    void operation().catch((err: unknown) => setError(mailError(err, fallback))).finally(() => {
      lock.current = false;
      setBusy(undefined);
    });
  }

  function startCooldown(seconds: number) {
    retryUntil.current = Date.now() + seconds * 1000;
    setRetryIn(seconds);
  }

  function requestCode() {
    if (!settings || !canRequestCode || retryUntil.current > Date.now() || !senderInput.current?.reportValidity()) return;
    run('code', async () => {
      const email = senderEmail.trim().toLowerCase();
      if (email !== settings.senderEmail) {
        // 改绑地址时保留已保存的默认模板，不上传本次投递草稿。
        const saved = await saveMailSettings({ ...settings, senderEmail: email });
        setSettings(saved);
        setSenderEmail(saved.senderEmail);
        setChangingSender(false);
        if (saved.senderVerified) return;
      }
      try {
        const { retryAfter } = await sendVerificationCode();
        startCooldown(retryAfter);
      } catch (error) {
        if (error instanceof ApiError && error.status === 429) {
          // 当前服务端限流错误可能未附带剩余秒数，此时按完整频控窗口等待。
          startCooldown(error.retryAfter ?? VERIFICATION_COOLDOWN_FALLBACK);
        }
        throw error;
      }
      setCode('');
      setNotice('验证码已发送，请查收邮件。');
    }, '无法发送验证码，请稍后重试。');
  }

  function verifyCode() {
    if (!settings || changingSender || senderChanged || !/^\d{6}$/.test(code)) return;
    run('verify', async () => {
      const verified = await confirmVerificationCode(code);
      setSettings({ ...settings, ...verified });
      setSenderEmail(verified.senderEmail);
      setCode('');
    }, '无法验证发件邮箱，请稍后重试。');
  }

  function toggleSettings() {
    if (!settings) return;
    setNotice('');
    setError(undefined);
    if (defaultDraft) {
      setDefaultDraft(undefined);
    } else {
      const { defaultSubject, defaultIntro, defaultSignature } = settings;
      setDefaultDraft({ defaultSubject, defaultIntro, defaultSignature });
    }
  }

  function saveDefaults(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!settings?.senderEmail || !defaultDraft) return;
    run('settings', async () => {
      const saved = await saveMailSettings({ ...defaultDraft, senderEmail: settings.senderEmail });
      const { defaultSubject, defaultIntro, defaultSignature } = saved;
      setSettings(saved);
      setDefaultDraft({ defaultSubject, defaultIntro, defaultSignature });
      setNotice('默认模板已保存。');
    }, '无法保存默认模板，请稍后重试。');
  }

  function applyTemplate(key: string, template: MailCopy) {
    setForm((draft) => ({ ...draft, ...copyFields(template) }));
    setSelected(key);
    setTemplateName(undefined);
    setError(undefined);
    setNotice('已填入主题、正文和署名。');
  }

  function saveTemplate() {
    const name = templateName?.trim();
    if (!name || !form.subject.trim()) return;
    if (currentTemplates.some((item) => item.name === name) && !window.confirm(`覆盖当前简历的「${name}」模板？`)) return;
    run('template', async () => {
      const saved = await saveMailTemplate(resume.id, { name, ...copyFields(form) });
      setTemplates((all) => [saved, ...all.filter((item) => item.id !== saved.id)]);
      setSelected(`saved:${saved.id}`);
      setTemplateName(undefined);
      setNotice('已保存，下次打开这份简历时自动填入。');
    }, '无法保存投递模板，请稍后重试。');
  }

  function removeTemplate(template: MailTemplate) {
    if (!window.confirm(`删除「${template.name}」模板？本次草稿会保留。`)) return;
    run('template', async () => {
      await deleteMailTemplate(template.id);
      setTemplates((all) => all.filter((item) => item.id !== template.id));
      setSelected('');
      setTemplateName(undefined);
      setNotice('模板已删除，本次草稿已保留。');
    }, '无法删除投递模板，请稍后重试。');
  }

  function changeSender() {
    if (!settings) return;
    setChangingSender(!changingSender);
    setSenderEmail(settings.senderEmail);
    setCode('');
    setNotice('');
    setError(undefined);
  }

  function changeField(field: keyof typeof form, value: string) {
    setForm((current) => ({ ...current, [field]: value }));
  }

  function deliver(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!verified || result || templateName !== undefined || !form.recipientEmail.trim() || !form.subject.trim()) return;
    run('delivery', async () => {
      const preview = previewRef?.current;
      const stillCurrent = () => previewRef?.current === preview
        && activeResume.current.id === resume.id && activeResume.current.document === resume.document;
      const layoutError = () => setError({ message: '简历未完成排版或已经更新，请确认预览后重试。' });
      if (!preview) return layoutError();
      try {
        await preview.preparePrint();
      } catch {
        return layoutError();
      }
      const pages = preview.getPrintPages();
      if (!stillCurrent() || !pages.length) return layoutError();
      const pdf = await exportResumePdf(pages, resume.document.title);
      const storageKey = await emailAttemptStorageKey([
        resume.id, resume.document, form.recipientEmail.trim().toLowerCase(), form.subject.trim(), form.intro, form.signature,
      ]);
      const currentPages = preview.getPrintPages();
      if (!stillCurrent() || currentPages.length !== pages.length || pages.some((page, index) => page !== currentPages[index])) return layoutError();
      if (pdf.size > MAX_PDF_BYTES) return setError({ message: 'PDF 附件超过 10 MiB，请减少简历图片后重试。' });

      const idempotencyKey = getAttemptKey(storageKey);
      if (!idempotencyKey) return setError({ message: '浏览器会话存储不可用，请允许站点存储后重试。' });
      let sent: ResumeEmailResult;
      try {
        sent = await sendResumeEmail(resume.id, { ...form, idempotencyKey, pdf, attachmentName });
      } catch (error) {
        // 只有后端 SMTP 失败是确定结果，不能把网关 502 当作投递失败。
        if (error instanceof ApiError && error.status === 502 && error.code === SMTP_SEND_FAILED) {
          clearAttemptKey(storageKey);
        }
        throw error;
      }
      if (sent?.status === 'failed') {
        clearAttemptKey(storageKey);
        return setError({ message: '投递失败，请稍后重试。' });
      }
      if (sent?.status !== 'sent' && sent?.status !== 'pending') throw new Error('无法确认投递结果。');
      setResult(sent);
      if (sent.status === 'sent') {
        clearAttemptKey(storageKey);
        onSent(sent);
      }
    }, '投递未完成，请稍后重试。');
  }

  function close() {
    if (!lock.current) onClose();
  }

  return (
    <dialog ref={dialog} aria-labelledby={headingId} className="resume-library" onCancel={(event) => { event.preventDefault(); close(); }} style={{ width: 'min(36rem, calc(100% - 2rem))', maxHeight: 'calc(100dvh - 2rem)', overflow: 'auto' }}>
      <div className="resume-library__heading" style={{ flexWrap: 'wrap' }}>
        <h2 id={headingId}>{defaultDraft ? '邮件设置' : '一键投递'}</h2>
        {settings && !result && <button disabled={!!busy} onClick={toggleSettings} style={touchTarget} title={defaultDraft ? '返回当前投递草稿' : '编辑默认邮件模板'} type="button">{defaultDraft ? '返回投递' : '邮件设置'}</button>}
        <button disabled={!!busy} onClick={close} style={touchTarget} title="关闭投递弹窗" type="button">关闭</button>
      </div>
      {result ? (
        <p role="status">{result.status === 'sent' ? '投递成功' : '投递处理中，请勿重复发送'}。附件：{result.attachmentName}</p>
      ) : settings && defaultDraft ? (
        <form onSubmit={saveDefaults}>
          <fieldset className="editor-fields" aria-busy={!!busy} disabled={!!busy} style={{ margin: 0, padding: 0, border: 0, minWidth: 0 }}>
            <label className="editor-field"><span>默认主题</span><input maxLength={200} value={defaultDraft.defaultSubject} onChange={(event) => setDefaultDraft({ ...defaultDraft, defaultSubject: event.target.value })} /></label>
            <label className="editor-field"><span>默认自我介绍正文</span><textarea rows={5} maxLength={4000} value={defaultDraft.defaultIntro} onChange={(event) => setDefaultDraft({ ...defaultDraft, defaultIntro: event.target.value })} /></label>
            <label className="editor-field"><span>默认署名</span><textarea rows={2} maxLength={1000} value={defaultDraft.defaultSignature} onChange={(event) => setDefaultDraft({ ...defaultDraft, defaultSignature: event.target.value })} /></label>
            {!settings.senderEmail && <p className="editor-field__hint">请先返回投递，填写发件邮箱并发送验证码，再保存默认模板。</p>}
            <button disabled={!settings.senderEmail} style={touchTarget} title="保存下次打开投递时使用的默认模板" type="submit">{busy === 'settings' ? '正在保存…' : '保存默认模板'}</button>
          </fieldset>
        </form>
      ) : settings ? (
        <form onSubmit={deliver}>
          <fieldset className="editor-fields" aria-busy={!!busy} disabled={!!busy} style={{ margin: 0, padding: 0, border: 0, minWidth: 0 }}>
            {verified && <label className="editor-field"><span>收件邮箱</span><input type="email" maxLength={254} required value={form.recipientEmail} onChange={(event) => changeField('recipientEmail', event.target.value)} /></label>}
            <label className="editor-field">
              <span>发件邮箱{verified ? '（已验证，用于接收回复）' : ''}</span>
              <input ref={senderInput} type="email" autoComplete="email" maxLength={254} required readOnly={verified} value={senderEmail} onChange={(event) => { setSenderEmail(event.target.value); setCode(''); setNotice(''); }} />
            </label>
            {(verified || changingSender) && <button onClick={changeSender} style={touchTarget} title={changingSender ? '继续使用原已验证邮箱' : '编辑新地址并重新验证发件邮箱'} type="button">{changingSender ? '取消更换' : '更换发件邮箱'}</button>}
            {verified ? <>
              <section className="mail-copy" aria-label="投递模板">
                <div className="mail-copy__heading">
                  <strong>投递模板</strong>
                  <button type="button" style={touchTarget} title="把本次文案保存到当前简历" onClick={() => setTemplateName(selectedTemplate?.name ?? '')}>保存为模板</button>
                </div>
                <div className="mail-copy__options">
                  {currentTemplates.map((item) => <button key={item.id} type="button" aria-pressed={item.id === selectedTemplate?.id} title={`填入${item.name}的邮件文案`} onClick={() => applyTemplate(`saved:${item.id}`, item)}><span aria-hidden="true">我的 · </span>{item.name}</button>)}
                  {presets.map((item) => <button key={item.name} type="button" aria-pressed={selected === item.name} title={`填入${item.name}的推荐文案`} onClick={() => applyTemplate(item.name, item)}>{item.name}</button>)}
                  <button type="button" aria-pressed={selected === 'default'} title="使用邮件设置中的通用默认模板" onClick={() => applyTemplate('default', defaultCopy(settings))}>通用默认</button>
                </div>
                {templateName !== undefined ? <div className="mail-copy__save">
                  <label className="editor-field"><span>模板名称</span><input maxLength={60} placeholder="例如：全栈 · 内推" value={templateName} onKeyDown={(event) => { if (event.key === 'Enter') event.preventDefault(); }} onChange={(event) => setTemplateName(event.target.value)} /></label>
                  <button type="button" style={touchTarget} disabled={!templateName.trim() || !form.subject.trim()} onClick={saveTemplate}>保存模板</button>
                  <button type="button" style={touchTarget} onClick={() => setTemplateName(undefined)}>取消</button>
                </div> : <div className="mail-copy__heading">
                  <span className="editor-field__hint">切换只替换主题、正文和署名，收件人和附件不变。</span>
                  {selectedTemplate && <button type="button" style={touchTarget} onClick={() => removeTemplate(selectedTemplate)}>删除模板</button>}
                </div>}
              </section>
              <label className="editor-field"><span>主题</span><input maxLength={200} required value={form.subject} onChange={(event) => changeField('subject', event.target.value)} /></label>
              <label className="editor-field"><span>自我介绍正文</span><textarea rows={8} maxLength={4000} value={form.intro} onChange={(event) => changeField('intro', event.target.value)} /></label>
              <label className="editor-field"><span>署名</span><textarea rows={2} maxLength={1000} value={form.signature} onChange={(event) => changeField('signature', event.target.value)} /></label>
              <label className="editor-field"><span>附件名</span><input readOnly value={attachmentName} /></label>
            </> : <>
              <p className="editor-field__hint">先验证发件邮箱，验证后才能投递。</p>
              <button disabled={retryIn > 0 || !canRequestCode} onClick={requestCode} style={touchTarget} title="向发件邮箱发送验证码" type="button">{busy === 'code' ? '正在发送验证码…' : retryIn > 0 ? `${retryIn} 秒后可重发` : '发送验证码'}</button>
              <label className="editor-field"><span>验证码</span><input autoComplete="one-time-code" inputMode="numeric" maxLength={6} value={code} onChange={(event) => setCode(event.target.value)} /></label>
              <button disabled={!settings.senderEmail || changingSender || senderChanged || !/^\d{6}$/.test(code)} onClick={verifyCode} style={touchTarget} title="验证发件邮箱" type="button">{busy === 'verify' ? '验证中…' : '验证发件邮箱'}</button>
            </>}
            <button disabled={!verified || templateName !== undefined || !form.recipientEmail.trim() || !form.subject.trim()} style={touchTarget} title="将当前简历作为 PDF 附件发送" type="submit">{busy === 'delivery' ? '投递中…' : '确认投递'}</button>
          </fieldset>
        </form>
      ) : !error ? <p role="status">正在加载邮箱设置…</p> : null}
      {notice && <p role="status">{notice}</p>}
      {error && <p className="resume-library__error" role="alert">{error.message}{error.requestId && <>（请求 ID：{error.requestId}）</>}</p>}
    </dialog>
  );
}

function mailError(error: unknown, fallback: string) {
  if (error instanceof ApiError) return { message: error.message, requestId: error.requestId };
  return { message: fallback };
}
