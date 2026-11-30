import { z } from 'zod';

const maxStringLength = 20_000;
const shortString = z.string().max(maxStringLength);
const nonEmptyString = z.string().min(1).max(maxStringLength).refine((value) => value.trim().length > 0, 'must not be blank');
export const idSchema = z.number().int().positive();
export const expectedUpdatedAtSchema = nonEmptyString.describe('刚读取到的 updatedAt 原值；发生冲突时重新读取并由用户确认后再更新。');
const canonicalUUIDPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export const templateIdSchema = z.enum([
  'minimal',
  'business',
  'creative',
  'tech',
  'editorial',
  'redline',
  'violet',
  'azure-chronicle',
  'mint-canvas',
  'scholarly-serif',
  'blue-sidebar',
  'navy-gutter',
]);

const profileSchema = z.object({
  fullName: shortString,
  headline: shortString,
  email: shortString,
  phone: shortString,
  location: shortString,
  website: shortString,
  avatarUrl: shortString,
  avatarStorageKey: z.string().max(36).refine((value) => value === '' || canonicalUUIDPattern.test(value), 'must be empty or a canonical lowercase UUID'),
  showAvatar: z.boolean(),
}).strict();

const sectionBase = {
  id: shortString,
  title: shortString,
  visible: z.boolean(),
};

const summarySectionSchema = z.object({
  ...sectionBase,
  type: z.literal('summary'),
  content: z.object({ markdown: shortString }).strict(),
}).strict();

const experienceItemSchema = z.object({
  id: shortString,
  company: shortString,
  role: shortString,
  startDate: shortString,
  endDate: shortString,
  location: shortString,
  achievements: shortString,
  highlightsMarkdown: shortString,
  showLocation: z.boolean(),
  showAchievements: z.boolean(),
}).strict();

const experienceSection = (type: 'work' | 'internship') => z.object({
  ...sectionBase,
  type: z.literal(type),
  content: z.object({ items: z.array(experienceItemSchema).max(100) }).strict(),
}).strict();

const projectItemSchema = z.object({
  id: shortString,
  name: shortString,
  role: shortString,
  startDate: shortString,
  endDate: shortString,
  location: shortString,
  link: shortString,
  introduction: shortString,
  techStack: shortString,
  achievements: shortString,
  highlightsMarkdown: shortString,
  showLocation: z.boolean(),
  showLink: z.boolean(),
  showIntroduction: z.boolean(),
  showTechStack: z.boolean(),
  showAchievements: z.boolean(),
}).strict();

const projectSectionSchema = z.object({
  ...sectionBase,
  type: z.literal('project'),
  content: z.object({ items: z.array(projectItemSchema).max(100) }).strict(),
}).strict();

const educationItemSchema = z.object({
  id: shortString,
  school: shortString,
  startDate: shortString,
  endDate: shortString,
  degree: shortString,
  college: shortString,
  major: shortString,
}).strict();

const educationSectionSchema = z.object({
  ...sectionBase,
  type: z.literal('education'),
  content: z.object({ items: z.array(educationItemSchema).max(100) }).strict(),
}).strict();

const skillItemSchema = z.object({
  id: shortString,
  name: shortString,
  note: shortString,
}).strict();

const skillsSectionSchema = z.object({
  ...sectionBase,
  type: z.literal('skills'),
  content: z.object({ items: z.array(skillItemSchema).max(100) }).strict(),
}).strict();

const campusItemSchema = z.object({
  id: shortString,
  name: shortString,
  role: shortString,
  highlightsMarkdown: shortString,
}).strict();

const campusSectionSchema = z.object({
  ...sectionBase,
  type: z.literal('campus'),
  content: z.object({ items: z.array(campusItemSchema).max(100) }).strict(),
}).strict();

const honourItemSchema = z.object({
  id: shortString,
  name: shortString,
}).strict();

const honoursSectionSchema = z.object({
  ...sectionBase,
  type: z.literal('honours'),
  content: z.object({ items: z.array(honourItemSchema).max(100) }).strict(),
}).strict();

export const resumeDocumentSchema = z.object({
  schemaVersion: z.literal(2),
  title: nonEmptyString,
  templateId: templateIdSchema,
  targetJobId: idSchema.optional(),
  profile: profileSchema,
  sections: z.array(z.discriminatedUnion('type', [
    summarySectionSchema,
    experienceSection('work'),
    experienceSection('internship'),
    projectSectionSchema,
    educationSectionSchema,
    skillsSectionSchema,
    campusSectionSchema,
    honoursSectionSchema,
  ])).max(50),
}).strict();

export const changeSummarySchema = nonEmptyString.describe('本次变更的简明摘要，说明新增、修改或保留了哪些内容。');
export const sourceSummarySchema = nonEmptyString.describe('事实来源摘要，说明内容依据的用户材料、原记录 ID 和读取时间；不得编造来源。');

export const resumeWriteInputShape = {
  title: nonEmptyString,
  templateId: templateIdSchema,
  content: resumeDocumentSchema.describe('符合 schemaVersion: 2 的完整 ResumeDocument；其 title/templateId 必须与顶层参数一致。'),
  changeSummary: changeSummarySchema,
  sourceSummary: sourceSummarySchema,
};

const resumeWriteInputObject = z.object(resumeWriteInputShape).strict();

const validateResumeDocumentBinding = (
  input: { title: string; templateId: string; content: ResumeDocument },
  context: z.RefinementCtx,
) => {
  if (input.content.title !== input.title || input.content.templateId !== input.templateId) {
    context.addIssue({
      code: z.ZodIssueCode.custom,
      path: ['content'],
      message: 'content.title and content.templateId must match the top-level title and templateId',
    });
  }
};

export const createResumeInputSchema = resumeWriteInputObject.superRefine(validateResumeDocumentBinding);

export const updateResumeInputSchema = resumeWriteInputObject.extend({
  id: idSchema,
  expectedUpdatedAt: expectedUpdatedAtSchema.describe('刚读取到的 updatedAt 原值；发生冲突时重新读取并由用户确认后再更新。'),
}).strict().superRefine(validateResumeDocumentBinding);

export const targetJobWriteInputShape = {
  company: z.string().max(200),
  position: z.string().max(200),
  requirements: z.string().trim().min(10).max(20_000),
  changeSummary: changeSummarySchema,
  sourceSummary: sourceSummarySchema,
};

const targetJobWriteInputObject = z.object(targetJobWriteInputShape).strict();

export const createTargetJobInputSchema = targetJobWriteInputObject;

export const updateTargetJobInputSchema = targetJobWriteInputObject.extend({
  id: idSchema,
  expectedUpdatedAt: nonEmptyString.describe('刚通过 list_target_jobs 读取到的 updatedAt 原值；发生冲突时重新读取并确认。'),
}).strict();

export type ResumeDocument = z.infer<typeof resumeDocumentSchema>;
export type CreateResumeInput = z.infer<typeof createResumeInputSchema>;
export type UpdateResumeInput = z.infer<typeof updateResumeInputSchema>;
export type CreateTargetJobInput = z.infer<typeof createTargetJobInputSchema>;
export type UpdateTargetJobInput = z.infer<typeof updateTargetJobInputSchema>;
