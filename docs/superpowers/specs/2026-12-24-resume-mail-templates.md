# 分简历投递模板

「一键投递」按当前简历优先填入最近保存的个人模板，其次按简历名称和岗位推荐全栈开发、AI Agent 或 Go 后端，未匹配则沿用通用默认。点击模板只换主题、正文、署名，不改收件地址和 PDF；修改草稿不自动保存，同名保存前确认覆盖。删除保留本次草稿，不发送邮件。

## 数据库设计

`mail_templates`：保存每份简历下的命名邮件文案。SQLite 启动迁移增表，不修改原 `mail_delivery_settings`、邮箱验证状态或简历内容。

|字段|类型|可空|默认值 / 约束|
|---|---|---|---|
|id|INTEGER|否|自增主键|
|tenant_id|INTEGER|否|无，外键 tenants.id，级联删除|
|resume_id|INTEGER|否|无，外键 resumes.id，级联删除|
|name|TEXT|否|无，去首尾空格后 1–60 字|
|subject|TEXT|否|无，去首尾空格后 1–200 字|
|intro|TEXT|否|空串，最多 4000 字|
|signature|TEXT|否|空串，最多 1000 字|
|created_at、updated_at|DATETIME|否|无，服务端写 UTC 时间|
|deleted_at|DATETIME|是|NULL，非空时不再展示|

租户、简历各自与模板为 1:N。唯一键 `(tenant_id,resume_id,name)` 用于同名更新和恢复；`idx_mail_templates_recent(tenant_id, updated_at DESC, id DESC)` 仅索引有效记录，用于按最近保存排序。保存时在同一条 SQL 里核对简历归属。删除时清空主题、正文、署名，只保留软删除标记及必要字段。

## 文件改动

```text
backend/internal/
  store/migrate.go                    修改：建表和索引
  mail/repository.go                  修改：模板读写接口
  mail/templates.go                   新增：模板模型、字段校验、sqlx 持久化
  httpapi/router.go                   修改：注册登录后可用的路由
  httpapi/mail_handler.go             修改：解析参数，调用邮件服务，返回统一响应
frontend/src/
  api/mail.ts                         修改：封装三个模板接口
  utils/mailTemplates.ts              新增：按岗位和当前简历经历生成主题、正文、署名
  components/ResumeEmailDialog.tsx    修改：预填、切换、保存和删除模板
  styles/global.css                   修改：模板按钮选中态及窄屏换行
```

## 接口文档

沿用登录 Cookie，从会话获取租户，禁止请求方指定租户。未登录统一返回 401。模板不包含发件凭据、收件人和附件。原邮件设置及投递接口保持不变。

### GET /api/mail/templates

读取当前租户所有有效模板，按最近修改优先排序，前端按 `resumeId` 选取当前简历的模板。

- 200：`{"code":0,"msg":"ok","data":[{"id":7,"resumeId":42,"name":"内推","subject":"应聘全栈开发工程师","intro":"您好，简历随信附上。","signature":"张三"}]}`，无记录时 `data` 为 `[]`。
- 401：`{"code":40101,"msg":"authentication required","data":null}`。

### POST /api/resumes/:id/mail-templates

新建或更新当前简历下的同名模板。请求 JSON：`{"name":"内推","subject":"应聘全栈开发工程师","intro":"您好，简历随信附上。","signature":"张三"}`。名称、主题必填，均禁止换行。无权访问的简历按不存在处理。

- 200：`{"code":0,"msg":"ok","data":{"id":7,"resumeId":42,"name":"内推","subject":"应聘全栈开发工程师","intro":"您好，简历随信附上。","signature":"张三"}}`。
- 400：`{"code":40003,"msg":"mail fields are invalid","data":null}`。

### DELETE /api/mail/templates/:id

按模板 ID 软删除，不能操作其他租户的模板。

- 200：`{"code":0,"msg":"ok","data":null}`。
- 404：`{"code":40402,"msg":"邮件模板不存在","data":null}`。
