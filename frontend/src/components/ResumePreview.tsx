import { forwardRef, useImperativeHandle, useLayoutEffect, useRef, useState, type MouseEvent } from 'react';
import { getTemplate } from '../templates/registry';
import type { ResumeDocument } from '../types/resume';
import { paginateResume } from '../utils/resumePagination';
import { ITEM_ANCHOR_ATTR, SECTION_ANCHOR_ATTR, type LocateHandler } from './ResumeLocate';

interface ResumePreviewProps {
  document: ResumeDocument;
  onLocate?: LocateHandler;
}

export interface ResumePreviewHandle {
  preparePrint: () => Promise<void>;
  getPngSource: () => HTMLElement | null;
  getPrintPages: () => HTMLElement[];
}

function waitForLayoutAssets(source: HTMLElement, signal: AbortSignal) {
  const owner = source.ownerDocument;
  // 强制计算一次布局，确保本次简历用到的字体已进入加载队列。
  source.getBoundingClientRect();
  const assets = [owner.fonts.ready, ...Array.from(source.querySelectorAll('img'), (image) => image.decode())];
  return new Promise<void>((resolve, reject) => {
    const clear = () => {
      window.clearTimeout(timeout);
      signal.removeEventListener('abort', unavailable);
    };
    const unavailable = () => {
      clear();
      reject(new Error('简历字体或图片尚未加载完成。'));
    };
    const timeout = window.setTimeout(unavailable, 8000);
    signal.addEventListener('abort', unavailable, { once: true });
    Promise.all(assets).then(() => { clear(); resolve(); }, (error) => { clear(); reject(error); });
  });
}

export const ResumePreview = forwardRef<ResumePreviewHandle, ResumePreviewProps>(function ResumePreview({ document, onLocate }, ref) {
  const { Renderer } = getTemplate(document.templateId);
  const viewportRef = useRef<HTMLDivElement>(null);
  const sourceRef = useRef<HTMLDivElement>(null);
  const measureRef = useRef<HTMLDivElement>(null);
  const rulerRef = useRef<HTMLDivElement>(null);
  const pagesRef = useRef<HTMLDivElement>(null);
  const startLayout = useRef<() => Promise<void>>();
  const current = useRef<{ work: Promise<void>; failed: boolean; pages?: HTMLElement[] }>();
  const [pageCount, setPageCount] = useState(0);
  const [status, setStatus] = useState<'pending' | 'ready' | 'error'>('pending');

  useLayoutEffect(() => {
    const viewport = viewportRef.current!;
    const paper = rulerRef.current!;
    const updateScale = () => {
      const width = paper.getBoundingClientRect().width;
      if (width) viewport.style.setProperty('--resume-scale', String(Math.min(1, viewport.clientWidth / width)));
    };
    updateScale();
    const observer = new ResizeObserver(updateScale);
    observer.observe(viewport);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    const source = sourceRef.current!.firstElementChild as HTMLElement;
    const measure = measureRef.current!;
    const ruler = rulerRef.current!;
    const output = pagesRef.current!;
    let controller: AbortController | undefined;
    const run = () => {
      controller?.abort();
      const { signal } = controller = new AbortController();
      setStatus('pending');
      const work = waitForLayoutAssets(source, signal).then(() => {
        if (signal.aborted) throw new Error('简历预览已经更新。');
        const pages = paginateResume(source, measure, ruler.getBoundingClientRect().height);
        const papers: HTMLElement[] = [];
        output.replaceChildren(...pages.map((page) => {
          const sheet = output.ownerDocument.createElement('div');
          const paper = output.ownerDocument.createElement('div');
          sheet.className = 'resume-sheet';
          paper.className = 'resume-paper';
          paper.append(page);
          sheet.append(paper);
          papers.push(paper);
          return sheet;
        }));
        job.pages = papers;
        setPageCount(pages.length);
        setStatus('ready');
      });
      const job: NonNullable<typeof current.current> = { work, failed: false };
      current.current = job;
      void work.catch(() => {
        if (signal.aborted) return;
        job.failed = true;
        setStatus('error');
      });
      return work;
    };
    startLayout.current = run;
    void run();
    return () => {
      controller?.abort();
      startLayout.current = undefined;
      current.current = undefined;
    };
  }, [document, onLocate, Renderer]);

  useImperativeHandle(ref, () => ({
    getPngSource: () => sourceRef.current,
    getPrintPages: () => current.current?.pages?.slice() ?? [],
    preparePrint: async () => {
      // 用户重试时重新尝试准备资源和分页。
      if (current.current?.failed) void startLayout.current?.();
      for (;;) {
        const job = current.current;
        if (!job) throw new Error('简历预览尚未准备好。');
        try { await job.work; } catch (error) { if (current.current === job) throw error; }
        if (current.current === job) return;
      }
    },
  }), []);

  const handleLocate = (event: MouseEvent<HTMLDivElement>) => {
    const button = (event.target as Element).closest('button.resume-locate');
    if (!button || !event.currentTarget.contains(button)) return;
    const sectionId = button.closest(`[${SECTION_ANCHOR_ATTR}]`)?.getAttribute(SECTION_ANCHOR_ATTR);
    const itemId = button.closest(`[${ITEM_ANCHOR_ATTR}]`)?.getAttribute(ITEM_ANCHOR_ATTR) ?? undefined;
    if (sectionId) onLocate?.({ sectionId, itemId });
  };

  return (
    <section className="resume-preview" aria-label="简历预览" data-testid="resume-preview" data-layout={status}>
      <div className="resume-preview__measurement" aria-hidden="true" ref={(node) => node?.setAttribute('inert', '')}>
        <div className="resume-preview__ruler" ref={rulerRef} />
        <div className="resume-preview__source" ref={sourceRef}><Renderer document={document} onLocate={onLocate} /></div>
        <div className="resume-preview__measure" ref={measureRef} />
      </div>
      <div aria-hidden="true" className="resume-preview__chrome">
        <span className="resume-preview__chrome-label"><i />实时预览</span>
        <span className="resume-preview__chrome-meta">A4 · 210 × 297 mm</span>
      </div>
      <div className="resume-preview__viewport" ref={viewportRef}>
        <div className="resume-preview__pages" ref={pagesRef} onClick={handleLocate} />
      </div>
      {status === 'ready' && <p className="resume-preview__status">A4 · 共 {pageCount} 页</p>}
      {status === 'error' && <p className="resume-preview__status" role="status">未能完成排版，请检查图片后重新导出。</p>}
      {status === 'pending' && <p className="resume-preview__status" role="status">正在排版简历…</p>}
    </section>
  );
});
