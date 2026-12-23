export function resumePrintTitle(title: string) {
  const normalized = title.trim().replace(/\s+/g, '-').replace(/[\\/:*?"<>|]/g, '');
  return normalized || '简历';
}
