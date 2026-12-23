# 简历所见即所得打印 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 A4 预览和 PDF 共用同一组可搜索的 DOM 页面。

**Architecture:** 固定纸张宽度下测量模板 HTML，在浏览器中按语义边界切分内容。预览和打印共用分页 DOM；打印只移除外围界面和屏幕缩放。

**Tech Stack:** React、TypeScript、CSS Paged Media、Chromium。

## Global Constraints

- A4 210 × 297 mm，保留 7 套模板、标题定位、PNG 和 Markdown 导出。
- 不新增依赖、数据库或 HTTP 接口；不将简历转成位图 PDF。
- 临时验证文件不提交；通过 `cd frontend && npm run build` 后仅提交本功能文件。

---

### Task 1: 测量与分页

**Files:** `frontend/src/utils/resumePagination.ts`、`frontend/src/templates/templates.css`、`frontend/src/styles/global.css`。

**Interfaces:** `paginateResume(source: HTMLElement, measure: HTMLElement, pageHeight: number): HTMLElement[]`。源为模板根节点；测量容器为固定 A4 宽度，纸张标尺提供实际高度。

- [x] 用 Chromium 挂载真实模板，断言单页与超长内容分别得到一页和多页，连续内容不丢不重。
- [x] 克隆 DOM 范围并测量最终片段；优先在章节、条目间断页，过长条目才按段落、列表项或文本行拆分。任何不能继续的布局返回错误，不裁掉内容。
- [x] 运行临时 Chromium 用例，核对断页、颜色、图片、链接和中英文长内容。

### Task 2: 预览与导出

**Files:** `frontend/src/components/ResumePreview.tsx`、`frontend/src/components/ResumeLibrary.tsx`、`frontend/src/app.tsx`、`frontend/src/styles/global.css`。

**Interfaces:** `ResumePreviewHandle` 提供 `preparePrint(): Promise<void>` 与 `getPngSource(): HTMLElement | null`。

- [x] 接入实页渲染、缩放和标题定位；隐藏测量区但保留原始长图导出来源。
- [x] 通过 `preparePrint()` 等待当前模板、图片字体和分页，失败时提示重试；打印 CSS 只保留分页结果。
- [x] 验证 PDF 页数与预览相同，移动端只缩放，打印预览与 PDF 颜色、内容、换行一致；回归 PNG、Markdown 及封面。
- [x] 构建，清理临时文件，检查状态和差异，提交中文 commit。
