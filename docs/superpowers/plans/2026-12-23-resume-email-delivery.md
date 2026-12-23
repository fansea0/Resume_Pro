# 简历邮箱投递 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有简历编辑器中实现发件邮箱验证、默认邮件模板和携带当前简历 PDF 的一键邮箱投递。

**Architecture:** 后端新增独立 `internal/mail` 领域包，使用 SQLite/sqlx 保存租户邮件设置、验证码挑战和投递幂等记录，通过可替换 `Mailer` 接口隔离标准库 SMTP。前端新增邮件 API 与投递弹窗，复用现有 A4 预览页面生成 PDF Blob 后以 multipart 上传；SMTP 实际 `From` 使用平台地址，用户验证邮箱写入 `Reply-To`。

**Tech Stack:** Go、Gin、sqlx、SQLite、标准库 `net/smtp`、React、TypeScript、现有 `html2canvas`、`jsPDF`。

**Spec:** `docs/superpowers/specs/2026-12-23-resume-email-delivery-design.md`

## Global Constraints

- 后端 HTTP 接口位于 `backend/internal/httpapi`，由 `NewRouter` 注册并可用 `httptest` 测试。
- 数据访问统一使用 `sqlx`；自动化测试使用独立内存 SQLite 和内存 Mailer，不连接真实 SMTP、Redis 或第三方服务。
- 业务日志只使用 `backend/internal/logging`，禁止业务代码直接导入 `logrus`。
- 任何 SMTP、数据库、验证码发送、PDF 生成失败都必须保留原始错误并走统一 5xx 日志链路。
- 不记录验证码、SMTP 密码、Cookie、PDF 内容、完整邮件正文或收件人列表。
- API 新接口使用 `{code, msg, data}`；现有旧接口保持兼容，前端客户端同时兼容旧错误字段。
- 统一 SMTP 配置从 `MAIL_ENABLED`、`MAIL_SMTP_HOST`、`MAIL_SMTP_PORT`、`MAIL_SMTP_USERNAME`、`MAIL_SMTP_PASSWORD`、`MAIL_FROM_ADDRESS`、`MAIL_FROM_NAME`、`MAIL_SMTP_STARTTLS` 读取。
- 验证码有效期 10 分钟、重发间隔 60 秒、最多错误 5 次；PDF 附件最大 10 MiB。
- 开发期测试文件在最终提交前必须删除，不能纳入版本控制。
- 每个完成的独立功能使用中文 `feat:`/`fix:`/`docs:` 提交；不触碰工作区中已有的无关改动。

---

### Task 1: 邮件领域模型、配置、数据库和 SMTP 适配器

**Files:**
- Create: `backend/internal/mail/config.go`
- Create: `backend/internal/mail/model.go`
- Create: `backend/internal/mail/mailer.go`
- Create: `backend/internal/mail/smtp.go`
- Create: `backend/internal/mail/repository.go`
- Modify: `backend/internal/store/migrate.go`
- Test: `backend/internal/mail/mail_test.go`（开发期临时，最终删除）

**Interfaces:**
- Produces `mail.Config`, `mail.LoadConfigFromEnv()`, `mail.NewSMTPMailer(config)`, `mail.Mailer`, `mail.Message`。
- `Mailer.Send(ctx context.Context, message Message) (string, error)` 发送纯文本/HTML 邮件并返回可选 provider message ID。
- Repository 提供租户设置、验证码挑战和投递记录的 CRUD 及状态迁移方法，服务层只依赖 repository 接口，不直接拼接 HTTP 响应。

- [ ] **Step 1: 写失败测试，先固定邮件配置和 SMTP 消息边界**

```go
func TestLoadConfigFromEnvRequiresEnabledSMTPFields(t *testing.T) {
    t.Setenv("MAIL_ENABLED", "true")
    t.Setenv("MAIL_SMTP_HOST", "smtp.example.com")
    t.Setenv("MAIL_SMTP_PORT", "587")
    t.Setenv("MAIL_FROM_ADDRESS", "noreply@example.com")
    cfg, err := LoadConfigFromEnv()
    require.NoError(t, err)
    require.True(t, cfg.Enabled)
    require.Equal(t, 587, cfg.Port)
}

func TestMessageKeepsReplyToAndAttachmentMetadata(t *testing.T) {
    message := Message{From: "noreply@example.com", ReplyTo: "me@example.com", To: "hr@example.com", Subject: "简历", Text: "您好", AttachmentName: "简历.pdf", Attachment: []byte("pdf")}
    require.Equal(t, "me@example.com", message.ReplyTo)
    require.Equal(t, "简历.pdf", message.AttachmentName)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd backend && go test ./internal/mail -run 'TestLoadConfigFromEnvRequiresEnabledSMTPFields|TestMessageKeepsReplyToAndAttachmentMetadata'`
Expected: FAIL，因为 `internal/mail` 包尚不存在。

- [ ] **Step 3: 实现配置、模型和 Mailer 接口**

`Config` 解析端口和布尔值，配置不完整时返回带上下文的错误；`MAIL_ENABLED=false` 返回 disabled 配置而不是启动失败。`Message` 至少包含 From、ReplyTo、To、Subject、Text、AttachmentName、AttachmentContentType 和 Attachment 字节。

- [ ] **Step 4: 实现 SMTP Mailer**

使用标准库 `net/smtp`，支持 STARTTLS；连接、认证、写信和关闭失败都返回原始错误。邮件 MIME 使用 multipart/mixed，正文使用 UTF-8 quoted-printable 或 base64，附件使用 base64；禁止把 SMTP 密码、验证码或完整正文写日志。

- [ ] **Step 5: 实现数据库迁移和 repository**

在现有迁移事务中新增 `mail_delivery_settings`、`mail_verification_challenges`、`resume_email_deliveries` 三表，创建 `idx_mail_verification_lookup (tenant_id, email, consumed_at, expires_at)`、投递状态索引和 `idempotency_key` 唯一索引。repository 方法必须带 context、tenantID，并让 SQL 可用内存 SQLite 验证。

- [ ] **Step 6: 增加 repository 和状态迁移测试**

测试租户隔离、设置 upsert、邮箱变化清空验证时间、验证码挑战过期/消费字段、投递 pending→sent/failed、幂等键唯一约束；测试使用独立 `:memory:` SQLite。

- [ ] **Step 7: 运行测试并提交**

Run: `cd backend && go test ./internal/mail ./internal/store`
Expected: PASS。提交：`git add backend/internal/mail backend/internal/store/migrate.go && git commit -m 'feat(mail): 增加邮件领域与SMTP适配器'`。

### Task 2: 邮箱设置、验证码和简历投递服务及 HTTP 路由

**Files:**
- Create: `backend/internal/mail/service.go`
- Create: `backend/internal/httpapi/mail_handler.go`
- Modify: `backend/internal/httpapi/router.go`
- Modify: `backend/cmd/server/main.go`
- Test: `backend/internal/httpapi/mail_handler_test.go`（开发期临时，最终删除）

**Interfaces:**
- Consumes Task 1 的 `mail.Repository`、`mail.Mailer`、`mail.Config`。
- Produces authenticated routes: `GET /api/mail/settings`、`PUT /api/mail/settings`、`POST /api/mail/settings/verification/send`、`POST /api/mail/settings/verification/confirm`、`POST /api/resumes/:id/email`。
- Service 方法固定为 `GetSettings`、`SaveSettings`、`SendVerificationCode`、`ConfirmVerificationCode`、`SendResumeEmail`，所有方法接收 `context.Context` 和 `tenantID`。

- [ ] **Step 1: 写失败的 service 测试**

覆盖：保存设置后默认未验证；保存新发件邮箱清空旧验证；验证码只保存哈希；60 秒重发被拒绝；错误 5 次后拒绝；成功确认更新 `sender_verified_at`；未验证不能投递；同一幂等键只发送一次；SMTP 失败将记录置为 failed。

- [ ] **Step 2: 写失败的路由级黑盒测试**

使用 `httptest` 调用 `httpapi.NewRouter`，注入内存 SQLite、fake Mailer、已认证 Cookie；覆盖设置读取/保存、验证码发送/确认、未认证 401、越权 404、未验证 409、非法收件邮箱 400、PDF 超限 400、SMTP 不可用 503、SMTP 失败 502 和重复幂等请求不重复发送。

- [ ] **Step 3: 实现 service 校验与状态流转**

规范化邮箱并调用 `auth.ValidEmail`；主题、intro、signature、收件邮箱和幂等键做长度限制；验证码用 `crypto/rand` 生成 6 位数字，使用带随机盐的哈希保存；成功确认必须匹配当前租户、邮箱和未消费挑战。投递先校验当前租户拥有简历，再校验已验证发件邮箱和 PDF `application/pdf`/10 MiB 限制，在事务中创建 pending 后调用 Mailer，按结果更新 sent/failed。

- [ ] **Step 4: 实现 `{code,msg,data}` 响应和错误映射**

新增 mail handler 只返回 approved contract；业务错误码使用 4xxxx/40xxx/41xxx/42xxx 分段，5xx 继续调用统一 `writeError` 记录 request ID。验证码、SMTP 密码、PDF 内容和完整正文不写响应或日志。

- [ ] **Step 5: 注册路由和服务装配**

`RouterConfig` 增加 MailService；认证路由全部挂在 `requireAuthentication`；`main.go` 读取配置，`MAIL_ENABLED=false` 时仍注册路由但投递返回 503，并记录能力降级。fake Mailer 仅用于测试装配。

- [ ] **Step 6: 运行后端测试和编译门禁**

Run: `cd backend && go test ./... && go build ./...`
Expected: PASS。提交：`git add backend/internal/mail/service.go backend/internal/httpapi/mail_handler.go backend/internal/httpapi/router.go backend/cmd/server/main.go && git commit -m 'feat(mail): 增加邮箱验证与简历投递接口'`。

### Task 3: 前端 PDF 生成、API 封装和投递弹窗

**Files:**
- Modify: `frontend/package.json`
- Modify: `frontend/package-lock.json`
- Create: `frontend/src/api/mail.ts`
- Create: `frontend/src/utils/exportResumePdf.ts`
- Create: `frontend/src/components/ResumeEmailDialog.tsx`
- Modify: `frontend/src/components/ResumeLibrary.tsx`
- Modify: `frontend/src/components/ResumePreview.tsx`
- Modify: `frontend/src/api/client.ts`
- Test: `frontend/src/utils/exportResumePdf.test.ts`（开发期临时，最终删除）

**Interfaces:**
- `exportResumePdf(pages: HTMLElement[], title: string): Promise<Blob>` returns one A4 PDF Blob and sanitizes the attachment filename with the existing resume-name rule.
- `mail.ts` exports `getMailSettings`, `saveMailSettings`, `sendVerificationCode`, `confirmVerificationCode`, `sendResumeEmail`.
- `ResumePreviewHandle` adds `getPrintPages(): HTMLElement[]` without removing `preparePrint` or `getPngSource`.
- `ResumeEmailDialog` receives `resume`, `previewRef`, `open`, `onClose`, and `onSent` props; it owns temporary form state and sending/verification UI state.

- [ ] **Step 1: 增加 jsPDF 依赖并写失败 PDF 工具测试**

测试 filename fallback、非法字符清理、空标题回退和 page count 参数校验；不要在 jsdom 中断言真实 canvas 像素。

Run: `cd frontend && npm test -- --run src/utils/exportResumePdf.test.ts`
Expected: FAIL，因为 PDF 工具尚不存在。

- [ ] **Step 2: 实现 PDF Blob 生成**

使用现有 `html2canvas` 将每个固定 A4 页面按 `EXPORT_SCALE` 渲染为 PNG，使用 `jsPDF` A4 portrait 页面逐页写入；所有页面使用相同像素比例，生成 `application/pdf` Blob。渲染失败抛出原始错误给调用方，不写日志、不吞错。

- [ ] **Step 3: 扩展前端 API 客户端**

`apiFetch` 检测 `FormData` 时不设置 `Content-Type: application/json`，交给浏览器自动生成 multipart boundary；解析新 `{code,msg,data}` 响应，同时保留现有 `{error,request_id}` 错误兼容。`sendResumeEmail` 通过 `FormData` 上传 recipientEmail、subject、intro、signature、idempotencyKey 和 pdf。

- [ ] **Step 4: 接入预览页节点**

`ResumePreview` 暴露已完成布局的 A4 pages，PDF 生成只读取当前简历的页面节点；布局未 ready 时由弹窗显示错误，不能生成半成品附件。

- [ ] **Step 5: 实现投递弹窗**

表单顺序为收件邮箱、发件邮箱、验证码、主题、自我介绍正文、署名、附件名。发件邮箱未验证时显示发送验证码流程并禁用投递；发送验证码按钮按 retryAfter 倒计时；正文使用独占一行的多行控件。读取默认模板，修改只保留在当前弹窗。

- [ ] **Step 6: 接入“一键投递”入口**

`ResumeLibrary` 增加按钮，打开 `ResumeEmailDialog`；发送时等待 `preparePrint`，调用 `getPrintPages` 生成 PDF，生成 UUID 幂等键并调用 mail API；发送中禁用表单和关闭按钮，成功显示附件名称，失败显示服务端泛化文案与 request ID。

- [ ] **Step 7: 运行前端测试和构建门禁**

Run: `cd frontend && npm test -- --run src/utils/exportResumePdf.test.ts && npm run build`
Expected: PASS。提交：`git add frontend/package.json frontend/package-lock.json frontend/src && git commit -m 'feat(mail): 增加简历邮箱投递界面'`。

### Task 4: 集成复核、临时文件清理和最终门禁

**Files:**
- Modify only files from Tasks 1–3 if integration fixes are required.
- Delete: `backend/internal/mail/mail_test.go`
- Delete: `backend/internal/httpapi/mail_handler_test.go`
- Delete: `frontend/src/utils/exportResumePdf.test.ts`

- [ ] **Step 1: 检查接口字段和前后端状态码**

逐项核对设置字段、验证码状态、multipart 字段、附件名、幂等键和 `{code,msg,data}` 响应；确认未认证、越权、未验证和 SMTP 失败路径与规格一致。

- [ ] **Step 2: 清理开发期测试文件**

删除上面列出的临时测试文件；不得删除或覆盖用户已有的测试文件。

- [ ] **Step 3: 运行最终门禁**

Run: `cd backend && go build ./... && cd ../frontend && npm run build && cd .. && git diff --check`
Expected: 三个命令退出码均为 0；只保留源代码、迁移、受控配置和设计相关提交，工作区已有无关改动保持原样。

- [ ] **Step 4: 检查 Git 状态并提交集成修复**

Run: `git status --short`
Expected: 不出现临时测试文件、构建输出或依赖目录。若有本次集成修复，提交：`git add <本次改动文件> && git commit -m 'fix(mail): 完成邮箱投递集成'`。

## Commit Sequence

1. `feat(mail): 增加邮件领域与SMTP适配器`
2. `feat(mail): 增加邮箱验证与简历投递接口`
3. `feat(mail): 增加简历邮箱投递界面`
4. `fix(mail): 完成邮箱投递集成`（仅在确实有集成修复时提交）
