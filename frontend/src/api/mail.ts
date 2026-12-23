import { apiFetch } from './client';

export interface MailSettingsInput {
  senderEmail: string;
  defaultSubject: string;
  defaultIntro: string;
  defaultSignature: string;
}

export type SenderVerification = { senderEmail: string; senderVerified: boolean };
export type MailSettings = MailSettingsInput & SenderVerification;

export function getMailSettings() {
  return apiFetch<MailSettings>('/api/mail/settings');
}

export function saveMailSettings(settings: MailSettingsInput) {
  return apiFetch<MailSettings>('/api/mail/settings', {
    method: 'PUT',
    body: JSON.stringify({
      senderEmail: settings.senderEmail,
      defaultSubject: settings.defaultSubject,
      defaultIntro: settings.defaultIntro,
      defaultSignature: settings.defaultSignature,
    }),
  });
}

export function sendVerificationCode() {
  return apiFetch<{ expiresIn: number; retryAfter: number }>('/api/mail/settings/verification/send', { method: 'POST' });
}

export function confirmVerificationCode(code: string) {
  return apiFetch<SenderVerification>('/api/mail/settings/verification/confirm', {
    method: 'POST',
    body: JSON.stringify({ code }),
  });
}

interface ResumeEmailInput {
  recipientEmail: string;
  subject: string;
  intro: string;
  signature: string;
  idempotencyKey: string;
  pdf: Blob;
  attachmentName: string;
}

export interface ResumeEmailResult {
  deliveryId: number;
  status: 'sent' | 'pending' | 'failed';
  attachmentName: string;
}

export function sendResumeEmail(resumeId: number, input: ResumeEmailInput) {
  const body = new FormData();
  body.append('recipientEmail', input.recipientEmail);
  body.append('subject', input.subject);
  body.append('intro', input.intro);
  body.append('signature', input.signature);
  body.append('idempotencyKey', input.idempotencyKey);
  body.append('pdf', input.pdf, input.attachmentName);
  return apiFetch<ResumeEmailResult>(`/api/resumes/${resumeId}/email`, { method: 'POST', body });
}
