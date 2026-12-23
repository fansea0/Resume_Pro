import html2canvas from 'html2canvas';
import { resumePrintTitle } from './resumePrint';

const EXPORT_SCALE = 2;

export function resumePdfFilename(title: string): string {
  const suffix = '.pdf';
  const encoder = new TextEncoder();
  let bytes = suffix.length;
  let name = '';
  for (const character of resumePrintTitle(title)) {
    bytes += encoder.encode(character).length;
    if (bytes > 255) break;
    name += character;
  }
  return name + suffix;
}

export async function exportResumePdf(pages: HTMLElement[], title: string): Promise<Blob> {
  if (!pages.length) throw new Error('简历尚未完成排版。');

  const { jsPDF } = await import('jspdf');
  const pdf = new jsPDF({ orientation: 'portrait', format: 'a4', compress: true });
  pdf.setProperties({ title: resumePrintTitle(title) });
  const { width, height } = pdf.internal.pageSize;

  for (const [index, page] of pages.entries()) {
    const canvas = await html2canvas(page, {
      backgroundColor: '#ffffff',
      scale: EXPORT_SCALE,
      useCORS: true,
      logging: false,
      onclone: (_document, paper) => {
        // 预览在窄屏会缩小，截图仍按原始 A4 尺寸排版。
        paper.style.transform = 'none';
        paper.style.overflow = 'hidden';
      },
    });
    if (index > 0) pdf.addPage();
    pdf.addImage(canvas.toDataURL('image/png'), 'PNG', 0, 0, width, height, undefined, 'FAST');
  }

  return pdf.output('blob');
}
