# 简历邮箱投递设计

## 1. 概述

为简历编辑器增加“一键投递”能力：用户配置并验证自己的发件邮箱，填写收件邮箱和本次邮件内容，系统使用统一 SMTP 发送当前简历 PDF。

核心决策：

- 使用部署环境配置的统一 SMTP，不保存用户邮箱密码或 SMTP 授权码。
- 用户发件邮箱通过验证码验证；邮件实际 `From` 使用平台 SMTP 地址，已验证用户邮箱写入 `Reply-To`。
- 收件邮箱只做必填、格式和长度校验，不额外向收件人发送验证码。
- 默认保存邮件主题、自我介绍正文和署名；发送弹窗允许本次临时修改，临时修改不覆盖默认模板。
- 每次只投递一个收件人，附件只包含当前简历 PDF。
- PDF 必须在前端按当前 A4 分页结果程序化生成 Blob，再上传给后端；不复用无法被脚本读取的浏览器 `window.print()` 输出。

不做：多个收件人、抄送/密送、邮箱 OAuth、用户自带 SMTP、异步队列、投递历史页面、可访问简历链接。

## 2. 数据库设计

统一使用 SQLite、`sqlx` 和现有迁移事务；所有表保留 `created_at`、`updated_at`，需要撤销的配置保留 `deleted_at`，查询默认排除软删除数据。

### 2.1 `mail_delivery_settings`

用途：保存租户的发件邮箱和默认邮件模板；一个租户最多一条有效记录。

| 字段 | 类型 | 空值 | 默认值 | 主键/唯一键/索引 | 说明 |
|---|---|---|---|---|---|
| `id` | INTEGER | 否 | 自增 | PK | 配置 ID |
| `tenant_id` | INTEGER | 否 | - | UNIQUE、FK `tenants.id` | 所属租户 |
| `sender_email` | TEXT | 否 | - | - | 用户验证的发件邮箱 |
| `sender_verified_at` | DATETIME | 是 | NULL | - | 验证成功时间；为空表示未验证 |
| `default_subject` | TEXT | 否 | `''` | - | 默认邮件主题 |
| `default_intro` | TEXT | 否 | `''` | - | 默认自我介绍正文 |
| `default_signature` | TEXT | 否 | `''` | - | 默认署名 |
| `created_at` | DATETIME | 否 | - | - | 创建时间 |
| `updated_at` | DATETIME | 否 | - | - | 修改时间 |
| `deleted_at` | DATETIME | 是 | NULL | - | 软删除时间 |

### 2.2 `mail_verification_challenges`

用途：保存发件邮箱验证码挑战，控制过期、重发和错误尝试；不保存验证码明文。

| 字段 | 类型 | 空值 | 默认值 | 主键/唯一键/索引 | 说明 |
|---|---|---|---|---|---|
| `id` | INTEGER | 否 | 自增 | PK | 挑战 ID |
| `tenant_id` | INTEGER | 否 | - | INDEX、FK `tenants.id` | 所属租户 |
| `email` | TEXT | 否 | - | 组合索引的一部分 | 待验证邮箱，规范化为小写并去首尾空白 |
| `code_hash` | TEXT | 否 | - | - | 验证码哈希 |
| `expires_at` | DATETIME | 否 | - | INDEX | 过期时间，默认 10 分钟 |
| `attempt_count` | INTEGER | 否 | `0` | - | 已失败次数 |
| `last_sent_at` | DATETIME | 否 | - | - | 最近一次发送时间 |
| `consumed_at` | DATETIME | 是 | NULL | - | 成功使用时间 |
| `created_at` | DATETIME | 否 | - | - | 创建时间 |
| `updated_at` | DATETIME | 否 | - | - | 修改时间 |

### 2.3 `resume_email_deliveries`

用途：记录一次简历投递的幂等状态和结果，用于防重复发送及排障，不提供投递历史页面。

| 字段 | 类型 | 空值 | 默认值 | 主键/唯一键/索引 | 说明 |
|---|---|---|---|---|---|
| `id` | INTEGER | 否 | 自增 | PK | 投递 ID |
| `tenant_id` | INTEGER | 否 | - | INDEX、FK `tenants.id` | 所属租户 |
| `resume_id` | INTEGER | 否 | - | INDEX、FK `resumes.id` | 使用的简历 |
| `idempotency_key` | TEXT | 否 | - | UNIQUE | 防止重复点击重复发信 |
| `sender_email` | TEXT | 否 | - | - | 实际写入 `Reply-To` 的地址 |
| `recipient_email` | TEXT | 否 | - | - | 收件邮箱 |
| `subject` | TEXT | 否 | - | - | 实际发送主题 |
| `attachment_name` | TEXT | 否 | - | - | PDF 附件名 |
| `status` | TEXT | 否 | `pending` | INDEX | `pending`/`sent`/`failed` |
| `provider_message_id` | TEXT | 是 | NULL | - | SMTP 服务返回的消息 ID（若有） |
| `error_message` | TEXT | 是 | NULL | - | 脱敏后的失败原因 |
| `created_at` | DATETIME | 否 | - | - | 创建时间 |
| `sent_at` | DATETIME | 是 | NULL | - | 成功时间 |
| `failed_at` | DATETIME | 是 | NULL | - | 失败时间 |

表关系：`tenants` 1:1 `mail_delivery_settings`；`tenants` 1:N `mail_verification_challenges`；`tenants` 1:N `resume_email_deliveries`；`resumes` 1:N `resume_email_deliveries`。迁移创建 `idx_mail_verification_lookup (tenant_id, email, consumed_at, expires_at)` 组合索引，验证码查询命中该索引；投递幂等查询命中 `idempotency_key` 唯一索引；简历权限查询命中 `(tenant_id, id)` 既有索引/主键组合。

## 3. 配置与外部依赖

新增统一 SMTP 配置，全部从环境变量读取：

- `MAIL_SMTP_HOST`
- `MAIL_SMTP_PORT`
- `MAIL_SMTP_USERNAME`
- `MAIL_SMTP_PASSWORD`
- `MAIL_FROM_ADDRESS`
- `MAIL_FROM_NAME`
- `MAIL_SMTP_STARTTLS`
- `MAIL_ENABLED`

`MAIL_ENABLED=false` 或配置不完整时，路由仍注册，投递接口返回 503；启动阶段记录装配状态，不记录密码和完整邮箱内容。

发信接口通过内部 `Mailer` 接口隔离 SMTP 实现，自动化测试使用内存替身，不连接真实 SMTP。

## 4. 文件树改动

```text
backend/
├── cmd/server/main.go                              [修改] 读取 SMTP 配置并装配邮件服务
├── internal/httpapi/
│   ├── router.go                                   [修改] 注册认证后的邮箱设置与投递路由
│   └── mail_handler.go                             [新增] 参数解析、权限校验和响应映射
├── internal/mail/
│   ├── config.go                                   [新增] SMTP 环境配置和校验
│   ├── model.go                                    [新增] 设置、验证码、投递状态模型
│   ├── repository.go                               [新增] sqlx 查询、写入和状态迁移
│   ├── service.go                                  [新增] 验证码、模板、幂等和投递编排
│   └── smtp.go                                     [新增] SMTP Mailer 实现
└── internal/store/migrate.go                       [修改] 新增三张表、约束和索引

frontend/
├── package.json                                    [修改] 增加程序化 PDF 生成依赖
├── package-lock.json                               [修改] 锁定依赖
└── src/
    ├── api/
    │   ├── client.ts                               [修改] 兼容新响应信封及 multipart 请求
    │   └── mail.ts                                 [新增] 邮箱设置、验证码和投递接口封装
    ├── components/
    │   ├── ResumeEmailDialog.tsx                   [新增] 投递弹窗、验证流程和发送状态
    │   ├── ResumeLibrary.tsx                       [修改] 增加“一键投递”入口
    │   └── ResumePreview.tsx                       [修改] 暴露当前 A4 页面节点供 PDF 生成
    └── utils/
        └── exportResumePdf.ts                      [新增] 将 A4 页面生成 PDF Blob
```

前端组件只负责页面和交互；模板内容、简历保存、SMTP 密钥和验证码校验不放在前端。PDF 生成复用当前预览已经完成的分页 DOM，不再次按屏幕宽度排版。

## 5. 数据流与业务规则

### 5.1 保存模板

1. 前端读取 `GET /api/mail/settings`，不存在配置时显示空表单。
2. 用户填写发件邮箱、默认主题、自我介绍和署名，调用 `PUT /api/mail/settings`。
3. 发件邮箱变化时，服务端清空 `sender_verified_at`，已有验证不沿用到新地址。
4. 主题、正文、署名分别限制长度；正文使用多行输入框，保存时保留换行。

### 5.2 验证发件邮箱

1. 用户点击发送验证码，服务端校验邮箱格式和验证码频控。
2. 服务端生成 6 位随机验证码，只保存哈希，并通过统一 SMTP 发到该邮箱。
3. 验证码 10 分钟有效，60 秒内不能重复发送，最多错误 5 次；成功后标记挑战已消费并更新 `sender_verified_at`。
4. 发送验证码和验证失败均返回业务错误；原始验证码不写日志、不放响应体。

### 5.3 一键投递

1. 前端打开投递弹窗，加载默认模板和发件邮箱状态。
2. 用户填写收件邮箱，临时修改主题、自我介绍和署名。
3. 前端等待当前简历布局就绪，生成 `简历名称.pdf`，限制附件不超过 10 MiB。
4. 前端发送 `multipart/form-data`，同时携带 PDF 和 `idempotencyKey`。
5. 服务端校验登录态、简历归属、发件邮箱已验证、收件邮箱格式、字段长度、PDF MIME/大小和幂等键。
6. 服务端在事务中创建 `pending` 记录；SMTP 成功后更新 `sent`，失败后更新 `failed` 并返回 502。
7. 相同幂等键再次请求时返回既有结果，不重新发信；`pending` 记录不自动重试，避免重复投递。

## 6. 接口文档

新接口使用 `{code, msg, data}` 信封；成功 `code=0`，失败 `data=null`。现有旧接口保持兼容，前端 API 客户端同时兼容旧错误字段，避免本功能影响已有页面。

### 6.1 `GET /api/mail/settings`

用途：读取当前租户的邮箱设置。

正常：

```json
{
  "code": 0,
  "msg": "ok",
  "data": {
    "senderEmail": "me@example.com",
    "senderVerified": true,
    "defaultSubject": "应聘 Go 后端开发工程师",
    "defaultIntro": "您好，我是张三，有多年 Go 后端开发经验，随信附上我的简历。",
    "defaultSignature": "张三\\n13800000000"
  }
}
```

报错：

```json
{
  "code": 40101,
  "msg": "authentication required",
  "data": null
}
```

### 6.2 `PUT /api/mail/settings`

用途：保存发件邮箱和默认邮件模板。

请求：

```json
{
  "senderEmail": "me@example.com",
  "defaultSubject": "应聘 Go 后端开发工程师",
  "defaultIntro": "您好，我是张三，有多年 Go 后端开发经验，随信附上我的简历。",
  "defaultSignature": "张三\\n13800000000"
}
```

正常：返回保存后的设置，结构同 `GET`。

报错：

```json
{
  "code": 40001,
  "msg": "sender email is invalid",
  "data": null
}
```

### 6.3 `POST /api/mail/settings/verification/send`

用途：向当前配置的发件邮箱发送验证码。

正常：

```json
{
  "code": 0,
  "msg": "verification code sent",
  "data": { "expiresIn": 600, "retryAfter": 60 }
}
```

报错：

```json
{
  "code": 42901,
  "msg": "please wait before requesting another verification code",
  "data": null
}
```

### 6.4 `POST /api/mail/settings/verification/confirm`

请求：`{"code":"482913"}`。

正常：

```json
{
  "code": 0,
  "msg": "email verified",
  "data": { "senderEmail": "me@example.com", "senderVerified": true }
}
```

报错：

```json
{
  "code": 40002,
  "msg": "verification code is invalid or expired",
  "data": null
}
```

### 6.5 `POST /api/resumes/:id/email`

用途：将指定简历生成并投递为 PDF。

请求类型：`multipart/form-data`。

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `recipientEmail` | string | 是 | 单个收件邮箱 |
| `subject` | string | 是 | 本次主题 |
| `intro` | string | 是 | 本次自我介绍正文 |
| `signature` | string | 是 | 本次署名 |
| `idempotencyKey` | string | 是 | 前端生成的唯一幂等键 |
| `pdf` | file | 是 | 当前简历 PDF |

正常：

```json
{
  "code": 0,
  "msg": "resume email sent",
  "data": {
    "deliveryId": 18,
    "status": "sent",
    "attachmentName": "张三-Go后端简历.pdf"
  }
}
```

报错：

```json
{
  "code": 40901,
  "msg": "sender email has not been verified",
  "data": null
}
```

其他状态：收件邮箱或字段错误返回 400；简历不存在或越权返回 404；重复幂等键返回原投递结果；SMTP 未配置返回 503；SMTP 发送失败返回 502。

## 7. 日志、安全和错误处理

- SMTP 连接失败、验证码发送失败、验证码校验失败、PDF 生成失败、重复投递和状态迁移失败均记录结构化日志。
- 日志只记录模块、租户 ID、投递 ID、SMTP 主机、错误类型和请求 ID，不记录验证码、密码、Cookie、PDF 内容、完整正文或收件人列表。
- 统一 SMTP 密钥只从环境变量注入，启动日志只记录是否装配成功。
- 验证码保存哈希；发送频控和错误次数在数据库约束与服务层同时检查。
- 未验证发件邮箱禁止投递；收件邮箱只做格式验证，不以连接收件方 SMTP 的方式探测邮箱是否真实存在。
- 所有 5xx 通过 `writeError` 和 `requestLogger` 统一记录，并在响应中携带 `request_id`。

## 8. 实施与验收

1. 先完成数据库迁移、邮件配置和可替换 `Mailer` 接口。
2. 实现邮箱设置、验证码发送/确认和简历投递服务及 HTTP 接口。
3. 实现前端 PDF Blob 生成、投递 API 封装和投递弹窗。
4. 增加后端路由级黑盒测试替身，覆盖成功、参数错误、未认证、越权、未验证、验证码过期/超限、SMTP 失败和幂等重复请求；测试不连接真实 SMTP。
5. 增加前端构建检查，手工确认 PDF 文件名、正文临时修改、发送中禁用和失败提示。
6. 运行 `cd backend && go build ./...`、`cd frontend && npm run build`；开发期临时测试文件在提交前清理。

## 9. 风险与待确认事项

- 平台 SMTP 是否允许 `MAIL_FROM_ADDRESS` 使用部署域名，需在部署配置时确认；本设计不允许用户邮箱直接伪装成 `From`。
- SMTP 服务商是否返回稳定的 message ID，待接入时确认；没有则 `provider_message_id` 保持为空。
- 统一 SMTP 的实际发件域名需要配置 SPF、DKIM、DMARC，否则到达率由部署环境负责，不在本功能内解决。
