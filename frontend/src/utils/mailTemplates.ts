import type { MailCopy } from '../api/mail';
import type { ResumeDocument } from '../types/resume';

export type RoleTemplate = MailCopy & { name: string };

const roles = [
  { name: '全栈开发', job: '全栈开发工程师', match: /全栈|full[ -]?stack/i },
  { name: 'AI Agent', job: 'AI Agent 开发工程师', match: /agent|智能体/i },
  { name: 'Go 后端', job: 'Go 后端开发工程师', match: /\bgo(?:lang)?\b/i },
];

// 岗位决定推荐顺序。业绩、技术和项目细节只能来自当前附件里展示的经历。
export function roleTemplates(document: ResumeDocument): RoleTemplate[] {
  const name = document.profile.fullName.trim().replace(/[\r\n]+/g, ' ');
  const target = `${document.title} ${document.profile.headline}`;
  const preferred = roles.find((role) => role.match.test(target));
  if (!preferred || !name || name.length > 170) return [];
  const visible = document.sections.filter((section) => section.visible);
  const projects = visible.flatMap((section) => section.type === 'project' ? section.content.items : []);
  const work = visible.flatMap((section) => section.type === 'work' ? section.content.items : [])[0];
  const highlights = work?.highlightsMarkdown ?? '';
  const company = work?.company.trim().replace(/有限公司$/, '');
  const support = projects.find((item) => /客服.*工单/.test(item.name));
  const tickets = support?.highlightsMarkdown ?? '';
  const experience = company && /Go/i.test((work?.role ?? '') + highlights) && /审核/.test(highlights) && /发票/.test(highlights)
    ? `我在${company}做 Go 后端，负责过内容审核、发票和客服工单系统。` : '';
  const paragraphs: Record<string, string[]> = {};

  const app = projects.find((item) => /简历.*面试/.test(item.name) && item.showTechStack && /React/i.test(item.techStack) && /\bGo\b/i.test(item.techStack));
  if (app) {
    const product = app.name.split(/[|｜]/)[0].trim();
    const stack = /TypeScript/i.test(app.techStack) ? 'React 和 TypeScript' : 'React';
    const resumeInterview = /重启/.test(app.highlightsMarkdown) && /恢复|继续/.test(app.highlightsMarkdown) && /追问/.test(app.highlightsMarkdown);
    paragraphs['全栈开发'] = [
      `${experience}我做了一个叫 ${product} 的求职工具，可以在同一个地方改简历、练面试。简历编辑、模拟面试的页面用 ${stack} 写，后端接口用 Go 实现。`,
      resumeInterview ? '比如模拟面试，用户答完一道题，系统会根据回答决定是继续追问，还是进入下一题。我把面试进度保存在服务端，即使服务重启，也能接着上次的问题往下聊。' : '',
      app.showLink && app.link?.startsWith('https://github.com/') ? `项目源码：${app.link}` : '',
    ];
  }

  const agent = projects.find((item) => /Coding Agent/i.test(item.name) && item.showTechStack && /Eino/i.test(item.techStack));
  const ledSupport = company && /主导.*AI\s*客服/.test(highlights) && support;
  const workload = support?.showIntroduction && support.introduction?.match(/(?:减少|降低|下降)\s*近\s*(\d+(?:\.\d+)?%)/)?.[1];
  const customerStory = ledSupport && /资格/.test(tickets) && /转人工/.test(tickets)
    ? `我在${company}主导了 AI 客服项目。比如用户问规则，系统就查知识库；遇到需要实际办理的请求，系统先判断能不能自助办理。符合条件就给出入口，不符合的转人工。${workload && /人力工作量/.test(support?.introduction ?? '') ? `上线后初步统计，客服的人力工作量减少了近 ${workload}。` : ''}` : '';
  if (agent || customerStory) {
    const tasks = agent?.highlightsMarkdown ?? '';
    paragraphs['AI Agent'] = [
      customerStory,
      agent && /编码/.test(tasks) && /测试/.test(tasks) ? `我${customerStory ? '还' : ''}用 Eino 做了一个 Coding Agent 平台，把查代码、改代码和跑测试分给不同的 Agent。${/审批/.test(tasks) && /恢复/.test(tasks) ? '碰到需要人工审批的操作，任务会停下来等人确认。审批通过后，直接从上次停下的地方继续，不用重跑前面的步骤。' : ''}` : '',
    ];
  }

  if (support) {
    const scheduling = ['夜间', '冷启动', '最小负载', '优先级'].every((word) => tickets.includes(word));
    paragraphs['Go 后端'] = [
      experience || `我参与开发了${support.name}。`,
      scheduling ? '当时有个派单问题：夜里积压的工单到了早班，谁先上线，谁就容易一下子接到一大批。我给刚上线的客服限制了接单速度，再把工单优先派给手头任务少的人。紧急工单仍然排在前面。' : '',
      scheduling && /SLA/.test(tickets) ? '我还给每张工单加了计时，团队能直接看到哪些单子超时、整体达标率是多少。' : '',
    ];
  }

  return [preferred, ...roles.filter((role) => role !== preferred)].map(({ name: label, job }) => {
    const body = paragraphs[label]?.filter(Boolean) ?? [];
    const intro = [`您好，我是${name}，想应聘 ${job}。`, ...body, '简历随信附上，期待有机会和您聊聊。'].join('\n\n');
    return { name: label, subject: `应聘${job}｜${name}`, intro, signature: name };
  });
}
