import { useCallback, useEffect, useRef, useState } from 'react';
import { getCurrentUser, logout, type AuthUser } from './api/auth';
import { onUnauthorized } from './api/client';
import { createInterview, getInterview, type Interview } from './api/interviews';
import { AuthScreen } from './components/AuthScreen';
import { ResumeEditor } from './components/ResumeEditor';
import { ResumeDrafts } from './components/ResumeDrafts';
import { ResumeLibrary } from './components/ResumeLibrary';
import { ResumePreview, type ResumePreviewHandle } from './components/ResumePreview';
import type { LocateRequest, LocateTarget } from './components/ResumeLocate';
import { TemplateGallery } from './components/TemplateGallery';
import { TemplateAdmin } from './components/TemplateAdmin';
import { TargetJobsPage } from './pages/TargetJobsPage';
import { AgentAccessPage } from './pages/AgentAccessPage';
import { InterviewChat, type InterviewChatFinishedResult } from './components/InterviewChat';
import { InterviewConfigModal } from './components/InterviewConfigModal';
import { InterviewHistory } from './components/InterviewHistory';
import { InterviewReview } from './components/InterviewReview';
import type { ResumeAutosaveHandle } from './hooks/useResumeAutosave';
import { documentFromStored, listResumes, type StoredResume } from './api/resumes';
import { getTemplateStatus } from './api/templates';
import { templateRegistry } from './templates/registry';
import { createSampleResumeDocument, type TemplateId } from './types/resume';
import type { InterviewConfig, Interview as InterviewApiModel } from './api/interviews';
import type { TargetJob } from './types/targetJob';

type AppView = 'gallery' | 'drafts' | 'editor' | 'admin' | 'targetJobs' | 'interviews' | 'agentAccess';

function NavIcon({ name }: { name: 'back' | 'grid' | 'folder' }) {
  const paths = {
    back: <path d="M19 12H5m0 0 6-6m-6 6 6 6" />,
    grid: <><rect height="7" rx="1.5" width="7" x="4" y="4" /><rect height="7" rx="1.5" width="7" x="13" y="4" /><rect height="7" rx="1.5" width="7" x="4" y="13" /><rect height="7" rx="1.5" width="7" x="13" y="13" /></>,
    folder: <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />,
  } as const;
  return <svg aria-hidden="true" viewBox="0 0 24 24">{paths[name]}</svg>;
}

type AppRoute =
  | { view: 'gallery' | 'drafts' | 'admin' | 'targetJobs' | 'agentAccess' }
  | { view: 'editor'; resumeId: number | null }
  | { view: 'interviews'; interviewId: number | null };

function parseRoute(pathname: string): AppRoute {
  const segments = pathname.split('/').filter(Boolean);
  if (segments.length === 0) return { view: 'gallery' };
  if (segments.length === 1) {
    switch (segments[0]) {
      case 'drafts': return { view: 'drafts' };
      case 'editor': return { view: 'editor', resumeId: null };
      case 'target-jobs': return { view: 'targetJobs' };
      case 'interviews': return { view: 'interviews', interviewId: null };
      case 'agent-access': return { view: 'agentAccess' };
      case 'admin': return { view: 'admin' };
      default: return { view: 'gallery' };
    }
  }
  if (segments.length === 2 && /^[1-9]\d*$/.test(segments[1])) {
    const id = Number(segments[1]);
    if (Number.isSafeInteger(id)) {
      if (segments[0] === 'editor') return { view: 'editor', resumeId: id };
      if (segments[0] === 'interviews') return { view: 'interviews', interviewId: id };
    }
  }
  return { view: 'gallery' };
}

function pathForRoute(route: AppRoute) {
  switch (route.view) {
    case 'gallery': return '/';
    case 'drafts': return '/drafts';
    case 'targetJobs': return '/target-jobs';
    case 'agentAccess': return '/agent-access';
    case 'admin': return '/admin';
    case 'editor': return route.resumeId == null ? '/editor' : `/editor/${route.resumeId}`;
    case 'interviews': return route.interviewId == null ? '/interviews' : `/interviews/${route.interviewId}`;
  }
}

export default function App() {
  // Dev/preview mode: `?preview=<template-id>` renders a single template with
  // the fixed sample document so headless browsers can snapshot the cover PNG
  // for `frontend/public/template-previews/`. No auth, no network, no user data.
  // Expose the registry to headless preview scripts (see
  // `frontend/scripts/generate-template-previews.mjs`) so they can iterate ids
  // without rendering each template. Set once per page load.
  if (typeof window !== 'undefined') {
    (window as unknown as { __TEMPLATE_IDS__?: string[] }).__TEMPLATE_IDS__ = templateRegistry.map((t) => t.id);
  }

  if (typeof window !== 'undefined') {
    const params = new URLSearchParams(window.location.search);
    const previewId = params.get('preview') as TemplateId | null;
    if (previewId) {
      const template = templateRegistry.find((entry) => entry.id === previewId);
      if (template) {
        const sample = { ...createSampleResumeDocument(), templateId: previewId };
        const Renderer = template.Renderer;
        return (
          <main className="app-shell app-shell--preview">
            <Renderer document={sample} />
          </main>
        );
      }
    }
  }

  const [route, setRoute] = useState<AppRoute>(() => (
    typeof window !== 'undefined' ? parseRoute(window.location.pathname) : { view: 'gallery' }
  ));
  const view = route.view;
  const [resume, setResume] = useState(createSampleResumeDocument);
  const [selectedResumeId, setSelectedResumeId] = useState<number | null>(null);
  const [photoScope, setPhotoScope] = useState(0);
  const [draftReadError, setDraftReadError] = useState(false);
  const [authState, setAuthState] = useState<'loading' | 'authenticated' | 'unauthenticated'>('loading');
  const [user, setUser] = useState<AuthUser | null>(null);
  const [disabledTemplateIds, setDisabledTemplateIds] = useState<typeof resume.templateId[]>([]);
  const [targetJobsModalOpen, setTargetJobsModalOpen] = useState(false);
  const [templateReplacementMode, setTemplateReplacementMode] = useState(false);
  const [interviewStart, setInterviewStart] = useState<TargetJob | null>(null);
  const [interviewCreating, setInterviewCreating] = useState(false);
  const [interviewCreateError, setInterviewCreateError] = useState('');
  const [activeInterview, setActiveInterview] = useState<InterviewApiModel | null>(null);
  const [interviewMode, setInterviewMode] = useState<'chat' | 'review'>('chat');
  const [editorRouteError, setEditorRouteError] = useState(false);
  const [editorRouteRetry, setEditorRouteRetry] = useState(0);
  const [interviewRouteError, setInterviewRouteError] = useState(false);
  const [interviewRouteRetry, setInterviewRouteRetry] = useState(0);
  // 定位请求存在 state 里：无关重渲染拿到的是同一个对象引用，useLocateTarget 的 effect 不会重放。
  // 若改成每次渲染新建对象，用户每敲一个字编辑器都会被拽回被定位的区块。
  const [locateRequest, setLocateRequest] = useState<LocateRequest>();
  const locateNonce = useRef(0);
  const previewRef = useRef<ResumePreviewHandle>(null);
  const resumeAutosaveRef = useRef<ResumeAutosaveHandle | null>(null);
  const isMounted = useRef(false);
  const sessionEpoch = useRef(0);
  const templateStatusRequestVersion = useRef(0);

  // nonce 自增：连点同一目标时对象内容相同，靠引用变化让 effect 重放。
  const handleLocate = useCallback((target: LocateTarget) => {
    setLocateRequest({ ...target, nonce: ++locateNonce.current });
  }, []);

  const navigateTo = useCallback((next: AppRoute, options?: { replace?: boolean }) => {
    const path = pathForRoute(next);
    if (typeof window !== 'undefined') {
      if (options?.replace) {
        window.history.replaceState(null, '', path);
      } else if (window.location.pathname !== path) {
        window.history.pushState(null, '', path);
      }
    }
    setRoute((current) => (pathForRoute(current) === path ? current : next));
  }, []);

  // 未知路径统一退回模板主页，避免刷新后停在无法识别的地址上。
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const normalized = pathForRoute(parseRoute(window.location.pathname));
    if (window.location.pathname !== normalized) window.history.replaceState(null, '', normalized);
  }, []);

  const loadTemplateStatus = useCallback(async () => {
    const requestVersion = ++templateStatusRequestVersion.current;
    try {
      const status = await getTemplateStatus();
      if (isMounted.current && requestVersion === templateStatusRequestVersion.current) {
        setDisabledTemplateIds(status.disabledTemplateIds);
      }
      return isMounted.current && requestVersion === templateStatusRequestVersion.current;
    } catch {
      if (isMounted.current && requestVersion === templateStatusRequestVersion.current) {
        setDisabledTemplateIds([]);
      }
      return isMounted.current && requestVersion === templateStatusRequestVersion.current;
    }
  }, []);

  const resetTenantState = useCallback(() => {
    sessionEpoch.current += 1;
    setResume(createSampleResumeDocument());
    setSelectedResumeId(null);
    setDraftReadError(false);
    setTargetJobsModalOpen(false);
    setInterviewStart(null);
    setInterviewCreating(false);
    setInterviewCreateError('');
    setActiveInterview(null);
    setEditorRouteError(false);
    setInterviewRouteError(false);
    // 定位请求必须跟租户状态一起清：编辑器带 key 重新挂载时 effect 会跑一次，
    // 残留请求会让下一个会话一进编辑器就被拽走并闪一次高亮。
    setLocateRequest(undefined);
  }, []);

  useEffect(() => {
    let active = true;
    isMounted.current = true;
    getCurrentUser()
      .then(async (currentUser) => {
        if (!active) return;
        if (!(await loadTemplateStatus()) || !active) return;
        resetTenantState();
        setUser(currentUser);
        setAuthState('authenticated');
      })
      .catch(() => {
        if (active) {
          resetTenantState();
          setAuthState('unauthenticated');
        }
      });
    const removeUnauthorizedListener = onUnauthorized(() => {
      if (!active) return;
      templateStatusRequestVersion.current += 1;
      setDisabledTemplateIds([]);
      setUser(null);
      setAuthState('unauthenticated');
      resetTenantState();
    });
    return () => {
      active = false;
      isMounted.current = false;
      templateStatusRequestVersion.current += 1;
      removeUnauthorizedListener();
    };
  }, [loadTemplateStatus, resetTenantState]);

  useEffect(() => {
    const handlePopState = () => {
      setDraftReadError(false);
      setRoute(parseRoute(window.location.pathname));
    };
    window.addEventListener('popstate', handlePopState);
    return () => window.removeEventListener('popstate', handlePopState);
  }, []);

  // 离开编辑器视图就丢弃未消费的定位请求。编辑器随视图切换卸载重挂载，useLocateTarget 的
  // effect 会在新实例挂载时再跑一次；残留请求会让用户刚进编辑器就被拽到一个他早已离开的
  // 目标并闪一次高亮（点区块标题 → 模板主页 → 选模板即可复现）。
  // 放在这里而不是 navigateTo 里，是为了同时覆盖 navigateTo 与 popstate 两条切换路径。
  useEffect(() => {
    if (view !== 'editor') setLocateRequest(undefined);
  }, [view]);

  const selectTemplate = (templateId: typeof resume.templateId) => {
    if (templateReplacementMode) {
      setResume((current) => ({ ...current, templateId }));
      setTemplateReplacementMode(false);
      navigateTo({ view: 'editor', resumeId: selectedResumeId });
      return;
    }
    setResume((current) => ({ ...current, templateId }));
    setSelectedResumeId(null);
    navigateTo({ view: 'editor', resumeId: null });
  };

  const selectDraft = (draft: StoredResume) => {
    try {
      setResume(documentFromStored(draft));
      setSelectedResumeId(draft.id);
      setDraftReadError(false);
      navigateTo({ view: 'editor', resumeId: draft.id });
    } catch {
      setDraftReadError(true);
      navigateTo({ view: 'drafts' });
    }
  };
  const currentTemplate = templateRegistry.find((template) => template.id === resume.templateId);
  const renderedSessionEpoch = sessionEpoch.current;
  const changeResumeForSession = (nextResume: typeof resume) => {
    if (sessionEpoch.current === renderedSessionEpoch) setResume(nextResume);
  };
  const replaceEditorDocument = (nextResume: typeof resume) => {
    if (sessionEpoch.current !== renderedSessionEpoch) return;
    setPhotoScope((scope) => scope + 1);
    setResume(nextResume);
  };
  const changeSelectedResumeForSession = (id: number | null) => {
    if (sessionEpoch.current !== renderedSessionEpoch) return;
    if (id === null) setPhotoScope((scope) => scope + 1);
    setSelectedResumeId(id);
    if (route.view === 'editor' && route.resumeId !== id) {
      navigateTo({ view: 'editor', resumeId: id }, { replace: true });
    }
  };

  const routeResumeId = route.view === 'editor' ? route.resumeId : null;
  const routeInterviewId = route.view === 'interviews' ? route.interviewId : null;
  const editorRoutePending = routeResumeId !== null && selectedResumeId !== routeResumeId;
  const interviewRoutePending = routeInterviewId !== null && activeInterview?.id !== routeInterviewId;

  // 刷新 /editor/:id 时按地址里的 id 还原简历；只有内存里的选中 id 与地址不一致时才加载。
  useEffect(() => {
    if (authState !== 'authenticated' || routeResumeId === null || selectedResumeId === routeResumeId) return;
    let active = true;
    setEditorRouteError(false);
    listResumes()
      .then((items) => {
        if (!active) return;
        const found = items.find((item) => item.id === routeResumeId);
        if (!found) {
          setEditorRouteError(true);
          return;
        }
        try {
          const nextResume = documentFromStored(found);
          setResume(nextResume);
          setSelectedResumeId(found.id);
          setPhotoScope((scope) => scope + 1);
          setDraftReadError(false);
        } catch {
          setEditorRouteError(true);
        }
      })
      .catch(() => {
        if (active) setEditorRouteError(true);
      });
    return () => { active = false; };
  }, [authState, routeResumeId, selectedResumeId, editorRouteRetry]);

  // 刷新 /interviews/:id 时按 id 还原面试：进行中回到对话，已结束回到回顾。
  useEffect(() => {
    if (authState !== 'authenticated' || routeInterviewId === null || activeInterview?.id === routeInterviewId) return;
    let active = true;
    setInterviewRouteError(false);
    getInterview(routeInterviewId)
      .then((interview) => {
        if (!active) return;
        setActiveInterview(interview);
        setInterviewMode(interview.status === 'active' ? 'chat' : 'review');
      })
      .catch(() => {
        if (active) setInterviewRouteError(true);
      });
    return () => { active = false; };
  }, [authState, routeInterviewId, activeInterview?.id, interviewRouteRetry]);

  // 非管理员直接访问 /admin 时退回模板主页，避免停在空白页。
  useEffect(() => {
    if (authState === 'authenticated' && route.view === 'admin' && !user?.isAdmin) {
      navigateTo({ view: 'gallery' }, { replace: true });
    }
  }, [authState, navigateTo, route.view, user?.isAdmin]);

  const handleAuthenticated = async (nextUser: AuthUser) => {
    if (!(await loadTemplateStatus()) || !isMounted.current) return;
    resetTenantState();
    setUser(nextUser);
    setAuthState('authenticated');
  };

  const handleLogout = async () => {
    try {
      await logout();
    } finally {
      templateStatusRequestVersion.current += 1;
      setDisabledTemplateIds([]);
      setUser(null);
      setAuthState('unauthenticated');
      resetTenantState();
      navigateTo({ view: 'gallery' }, { replace: true });
    }
  };

  if (authState === 'loading') {
    return <main className="app-shell"><p aria-live="polite">正在验证登录状态…</p></main>;
  }

  const handleStartInterview = (targetJob: TargetJob) => {
    if (selectedResumeId == null) {
      window.alert('请先保存简历，再开始 AI 面试。');
      return;
    }
    setInterviewCreateError('');
    setInterviewStart(targetJob);
  };

  const handleInterviewConfirm = async (config: InterviewConfig) => {
    if (!interviewStart || selectedResumeId == null || interviewCreating) return;
    const sessionAtConfirm = sessionEpoch.current;
    setInterviewCreating(true);
    setInterviewCreateError('');
    try {
      const result = await createInterview(interviewStart.id, selectedResumeId, config);
      if (sessionEpoch.current !== sessionAtConfirm) return;
      setActiveInterview(result.interview);
      setInterviewMode('chat');
      setInterviewStart(null);
      navigateTo({ view: 'interviews', interviewId: result.interview.id });
    } catch (error) {
      if (sessionEpoch.current !== sessionAtConfirm) return;
      setInterviewCreateError(error instanceof Error && error.name === 'ApiError' ? error.message : '创建面试失败，请稍后重试。');
    } finally {
      setInterviewCreating(false);
    }
  };

  const handleInterviewFinished = (result: InterviewChatFinishedResult) => {
    setActiveInterview((current) => current ? {
      ...current,
      status: 'completed',
      overallGrade: result.overallGrade,
      overallReview: result.overallReview ?? null,
      completedAt: new Date().toISOString(),
    } : current);
    setInterviewMode('review');
  };

  const handleOpenInterview = (interview: InterviewApiModel) => {
    setActiveInterview(interview);
    setInterviewMode(interview.status === 'active' ? 'chat' : 'review');
    navigateTo({ view: 'interviews', interviewId: interview.id });
  };

  const handleExitInterview = () => {
    setActiveInterview(null);
    navigateTo({ view: 'interviews', interviewId: null }, { replace: true });
  };

  if (authState === 'unauthenticated') {
    return <main className="app-shell app-shell--auth"><AuthScreen onAuthenticated={handleAuthenticated} /></main>;
  }

  return (
    <main {...(targetJobsModalOpen ? { 'aria-hidden': true, inert: '' } : {})} className="app-shell">
      <header className="app-header">
        <div className="app-header__brand">
          <span aria-hidden="true" className="app-header__mark">
            <svg fill="none" stroke="currentColor" strokeLinecap="round" strokeWidth="1.8" viewBox="0 0 24 24">
              <path d="M5 10V5h5M19 14v5h-5" />
              <rect fill="var(--seal, #D9482B)" height="7" rx="1.2" stroke="none" width="7" x="8.5" y="8.5" />
            </svg>
          </span>
          <div className="app-header__brand-copy"><h1>简历生成器</h1><p>个人简历工作台</p></div>
        </div>
        <div className="app-header__actions">
          <nav aria-label="主要导航" className="app-navigation">
            <button aria-current={view === 'gallery' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'gallery' }); }} type="button">模板主页</button>
            <button aria-current={view === 'drafts' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'drafts' }); }} type="button">我的草稿</button>
            <button aria-current={view === 'targetJobs' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'targetJobs' }); }} type="button">目标岗位</button>
            <button aria-current={view === 'interviews' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'interviews', interviewId: null }); }} type="button">AI 面试</button>
            <button aria-current={view === 'agentAccess' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'agentAccess' }); }} type="button">Agent 授权</button>
            {user?.isAdmin && <button aria-current={view === 'admin' ? 'page' : undefined} onClick={() => { setDraftReadError(false); navigateTo({ view: 'admin' }); }} type="button">后台管理</button>}
          </nav>
          <div className="account-menu">
            <span aria-hidden="true" className="account-menu__avatar">{(user?.email ?? '?').slice(0, 1)}</span>
            <span className="account-menu__email" title={user?.email}>{user?.email}</span>
            <button onClick={handleLogout} type="button">退出登录</button>
          </div>
        </div>
      </header>
      {view === 'gallery' ? (
        <TemplateGallery currentTemplateId={resume.templateId} disabledTemplateIds={disabledTemplateIds} onCancelReplacement={() => { setTemplateReplacementMode(false); navigateTo({ view: 'editor', resumeId: selectedResumeId }); }} onManageTargetJobs={() => { setDraftReadError(false); navigateTo({ view: 'targetJobs' }); }} onSelect={selectTemplate} replacementMode={templateReplacementMode} />
      ) : view === 'targetJobs' ? (
        <TargetJobsPage onModalOpenChange={setTargetJobsModalOpen} />
      ) : view === 'agentAccess' ? (
        <AgentAccessPage />
      ) : view === 'interviews' ? (
        routeInterviewId !== null ? (
          interviewRoutePending ? (
            interviewRouteError ? (
              <section className="route-error" role="alert">
                <p>无法加载该面试记录，可能不存在或已被删除。</p>
                <div className="route-error__actions">
                  <button onClick={() => { setInterviewRouteError(false); setInterviewRouteRetry((count) => count + 1); }} type="button">重试</button>
                  <button onClick={() => navigateTo({ view: 'interviews', interviewId: null }, { replace: true })} type="button">返回面试列表</button>
                </div>
              </section>
            ) : (
              <p aria-live="polite" role="status">正在加载面试…</p>
            )
          ) : activeInterview && interviewMode === 'chat' ? (
            <InterviewChat interview={activeInterview} onExit={handleExitInterview} onFinished={handleInterviewFinished} />
          ) : activeInterview ? (
            <InterviewReview interview={activeInterview} onBack={handleExitInterview} />
          ) : null
        ) : (
          <InterviewHistory onOpen={handleOpenInterview} onStart={() => navigateTo({ view: 'targetJobs' })} />
        )
      ) : view === 'drafts' ? (
        <>
          {draftReadError && <p className="resume-library__error" role="alert">无法读取该简历内容。</p>}
          <ResumeDrafts onCreate={() => { setResume(createSampleResumeDocument()); setSelectedResumeId(null); setDraftReadError(false); navigateTo({ view: 'gallery' }); }} onSelect={selectDraft} />
        </>
      ) : view === 'admin' ? (
        user?.isAdmin ? <TemplateAdmin onDisabledTemplateIdsChange={setDisabledTemplateIds} /> : null
      ) : view === 'editor' ? (
        editorRoutePending ? (
          editorRouteError ? (
            <section className="route-error" role="alert">
              <p>无法加载该简历，可能不存在或已被删除。</p>
              <div className="route-error__actions">
                <button onClick={() => { setEditorRouteError(false); setEditorRouteRetry((count) => count + 1); }} type="button">重试</button>
                <button onClick={() => navigateTo({ view: 'drafts' }, { replace: true })} type="button">返回我的草稿</button>
              </div>
            </section>
          ) : (
            <p aria-live="polite" role="status">正在加载简历…</p>
          )
        ) : (
          <div className="resume-workspace" key={renderedSessionEpoch}>
            <aside className="resume-workspace__editor">
              <div className="editor-navigation">
                <div>
                  <button aria-label="返回模板主页" onClick={() => { setDraftReadError(false); navigateTo({ view: 'gallery' }); }} title="返回模板主页" type="button"><NavIcon name="back" /></button>
                  <button className="editor-navigation__secondary" onClick={() => { setTemplateReplacementMode(true); navigateTo({ view: 'gallery' }); }} type="button"><NavIcon name="grid" />更换模板</button>
                  <button className="editor-navigation__secondary" onClick={() => { setDraftReadError(false); navigateTo({ view: 'drafts' }); }} type="button"><NavIcon name="folder" />我的草稿</button>
                </div>
                <span>当前模板：{currentTemplate?.name ?? resume.templateId}</span>
              </div>
              <ResumeLibrary autosaveHandleRef={resumeAutosaveRef} document={resume} selectedId={selectedResumeId} onSelectedIdChange={changeSelectedResumeForSession} onChange={changeResumeForSession} onRestoreSample={() => replaceEditorDocument(createSampleResumeDocument())} onSelect={replaceEditorDocument} previewRef={previewRef} />
              <ResumeEditor document={resume} locateRequest={locateRequest} resumeId={selectedResumeId ?? undefined} photoScope={photoScope} onBeforeAiRewrite={(snapshot) => resumeAutosaveRef.current?.flush(snapshot) ?? Promise.resolve(false)} onChange={changeResumeForSession} onStartInterview={handleStartInterview} />
            </aside>
            <ResumePreview document={resume} onLocate={handleLocate} ref={previewRef} />
          </div>
        )
      ) : null}
      {interviewStart && (
        <InterviewConfigModal
          error={interviewCreateError}
          onCancel={() => { if (!interviewCreating) setInterviewStart(null); }}
          onConfirm={(config) => void handleInterviewConfirm(config)}
          submitting={interviewCreating}
          targetJobName={`${interviewStart.company.trim() || '未指定公司'} · ${interviewStart.position.trim() || '未指定职位'}`}
        />
      )}
    </main>
  );
}
