interface BreakPoint {
  node: Node;
  offset: number;
}

const SECTION = '[data-resume-section]';
const TITLE = '[data-resume-section-title]';

function after(element: Element, root: HTMLElement): BreakPoint {
  let child: Node = element;
  let parent = element.parentNode!;
  // 将容器末尾的断点提升，避免把空的章节或列表带到下一页。
  for (;;) {
    while (child.nextSibling?.nodeType === Node.TEXT_NODE && !child.nextSibling.textContent?.trim()) child = child.nextSibling;
    if (parent === root || child !== parent.lastChild) break;
    child = parent;
    parent = parent.parentNode!;
  }
  return { node: parent, offset: Array.prototype.indexOf.call(parent.childNodes, child) + 1 };
}

function fragment(root: HTMLElement, start?: BreakPoint, end?: BreakPoint) {
  const range = root.ownerDocument.createRange();
  range.selectNodeContents(root);
  if (start) range.setStart(start.node, start.offset);
  if (end) range.setEnd(end.node, end.offset);
  const copy = root.cloneNode(false) as HTMLElement;
  copy.append(range.cloneContents());
  return copy;
}

function continued(root: HTMLElement, point: BreakPoint) {
  const rest = fragment(root, point);
  const trail: Node[] = [];
  for (let node = point.node; node !== root; node = node.parentNode!) trail.unshift(node);
  let copy: Element = rest;
  // Range 保留中间容器，但有序列表需要延续原序号，拆开的同一项不重复打印标记。
  for (const original of trail) {
    if (original.nodeType !== Node.ELEMENT_NODE) break;
    const first = copy.firstElementChild;
    if (!first) break;
    copy = first;
    if (original instanceof HTMLOListElement && copy instanceof HTMLOListElement) {
      const child = trail[trail.indexOf(original) + 1];
      const offset = child ? Array.prototype.indexOf.call(original.childNodes, child) : point.offset;
      let number = original.start;
      for (let index = 0; index < original.childNodes.length; index++) {
        const item = original.childNodes[index];
        if (!(item instanceof HTMLLIElement)) continue;
        if (item.hasAttribute('value')) number = item.value;
        if (index >= offset) break;
        number++;
      }
      copy.start = number;
    }
    if (original instanceof HTMLLIElement) copy.classList.add('resume-list-continuation');
  }
  rest.classList.add('resume-template--continuation');
  return rest;
}

function boundaries(root: HTMLElement) {
  const primary: BreakPoint[] = [];
  const header: BreakPoint[] = [];
  const secondary: BreakPoint[] = [];
  const sections = Array.from(root.querySelectorAll<HTMLElement>(SECTION));
  const first = sections[0];
  if (first) {
    // 个人信息与独立联系方式作为整体，避免在二者之间分页。
    let group: Element = first;
    while (group.parentElement !== root) group = group.parentElement!;
    if (group.previousElementSibling) header.push(after(group.previousElementSibling, root));
  }
  for (const section of sections) {
    for (const body of section.children) {
      if (body.matches(TITLE)) continue;
      for (const element of body.querySelectorAll('p, li, br, dt + dd, [data-template-skills] > *')) {
        if (!element.closest('h1, h2, h3') && !element.matches('p:has(+ ul, + ol)')) secondary.push(after(element, root));
      }
      primary.push(after(body, root));
    }
  }
  // 文档查询是先父后子；断点应按容器结束位置排序。
  secondary.sort((a, b) => isBefore(root, a, b) ? -1 : isBefore(root, b, a) ? 1 : 0);
  return { primary, header: header[0], secondary };
}

function isBefore(root: HTMLElement, a: BreakPoint, b: BreakPoint) {
  const range = root.ownerDocument.createRange();
  range.setStart(b.node, b.offset);
  range.collapse(true);
  return range.comparePoint(a.node, a.offset) < 0;
}

function lastMatching<T>(values: T[], matches: (value: T) => boolean) {
  let lo = 0;
  let hi = values.length;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (matches(values[mid])) lo = mid + 1;
    else hi = mid;
  }
  return lo - 1;
}

function textBreaks(root: HTMLElement, limit?: BreakPoint, start?: BreakPoint) {
  const result: BreakPoint[] = [];
  const walker = root.ownerDocument.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const range = root.ownerDocument.createRange();
  let lastLine: number | undefined;
  let last: BreakPoint | undefined;
  for (let next = walker.nextNode(); next; next = walker.nextNode()) {
    const node = next as Text;
    if (!node.data.trim() || node.parentElement?.closest('h1, h2, h3, svg, header')) continue;
    if (start && isBefore(root, { node, offset: node.length }, start)) continue;
    if (limit && !isBefore(root, { node, offset: 0 }, limit)) break;
    // 不切开代理对、组合重音或 emoji；使用原始 DOM 的行位置而非按字符数估算。
    let offset = 0;
    for (const char of node.data.match(/\P{Mark}\p{Mark}*|\p{Mark}+/gu) ?? []) {
      range.setStart(node, offset);
      offset += char.length;
      range.setEnd(node, offset);
      const rect = range.getClientRects()[0];
      if (!rect || rect.width === 0) continue;
      const line = rect.bottom;
      if (last && lastLine !== undefined && line > lastLine + Math.max(4, rect.height / 2)) result.push(last);
      lastLine = line;
      last = { node, offset };
    }
  }
  return result;
}

/** 在未缩放的 A4 容器中测量候选片段；返回的 DOM 同时用于预览和打印。 */
export function paginateResume(source: HTMLElement, measure: HTMLElement, pageHeight: number): HTMLElement[] {
  let remaining = source.cloneNode(true) as HTMLElement;
  const pages: HTMLElement[] = [];
  const fits = (page: HTMLElement) => {
    measure.replaceChildren(page);
    return page.getBoundingClientRect().height <= pageHeight;
  };
  try {
    for (;;) {
      remaining.classList.add('resume-page-content');
      if (fits(remaining)) {
        pages.push(remaining);
        return pages;
      }
      const { primary, secondary, header } = boundaries(remaining);
      const fitsPrefix = (point: BreakPoint) => fits(fragment(remaining, undefined, point));
      let point: BreakPoint | undefined = primary[lastMatching(primary, fitsPrefix)];
      if (!point && header && fitsPrefix(header) && primary[0]) {
        const next = continued(remaining, header);
        const first = boundaries(next).primary[0];
        if (first && fits(fragment(next, undefined, first))) point = header;
      }
      if (!point) {
        const inner = secondary.filter((candidate) => !primary[0] || isBefore(remaining, candidate, primary[0]));
        point = inner[lastMatching(inner, fitsPrefix)];
      }
      if (!point) {
        measure.replaceChildren(remaining);
        const lines = textBreaks(remaining, primary[0], header);
        point = lines[lastMatching(lines, fitsPrefix)];
      }
      if (!point && header && fitsPrefix(header)) point = header;
      if (!point) throw new Error('简历存在无法放进 A4 的内容。');
      const page = fragment(remaining, undefined, point);
      const rest = continued(remaining, point);
      if (!rest.firstChild || !fits(page)) throw new Error('无法生成有效的简历分页。');
      pages.push(page);
      remaining = rest;
    }
  } finally {
    measure.replaceChildren();
  }
}
