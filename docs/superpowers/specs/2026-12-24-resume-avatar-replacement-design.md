# 简历证件照更换修复设计

## 概述

证件照更换复用 `avatarStorageKey`，文件覆盖成功后，上传接口仍返回相同 URL。编辑器与简历模板都直接使用该 URL，无法根据 `src` 变化重新加载图片。已在隔离环境通过同存储键连续上传复现，未操作用户环境。

推荐保留原存储键和原地覆盖机制，在每次上传成功后返回带新版本号的图片 URL。这样不会为换照额外占用一个头像配额。简历沿现有流程保存该 URL；旧 URL 继续兼容。不做格式扩展、存储重构或历史数据批量迁移。

## 数据库设计

无表、字段、索引、关联或审计规则变更。不新增头像版本字段；沿用简历 JSON 中的 `profile.avatarStorageKey` 和 `profile.avatarUrl`，版本号只作为 `avatarUrl` 的查询参数存储。现有头像所有权和配额规则不变。

## 文件树改动

```text
backend/internal/httpapi/
├── upload_handler.go   [修改] 存储成功后为 URL 追加独立 UUID 版本号
└── resume_handler.go   [修改] 兼容无版本旧 URL；新 URL 仅允许匹配当前用户及存储键的原始路径，并携带唯一合法的 v 参数
frontend/src/
├── app.tsx                          [修改] 标记主动切换草稿或恢复示例，不把自动保存分配 ID 当作切换
└── components/ResumeEditor.tsx      [修改] 上传完成后只把照片字段合并到当前简历；切换草稿或离开编辑器后，忽略旧上传响应
```

前端继续调用现有上传接口，并把返回的 URL 交给预览与自动保存；不增加依赖，不改变照片显隐设置。

## 接口文档

- `POST /api/uploads/avatar`：上传或更换证件照。仍使用 multipart 字段 `avatar`、`key` 和可选的 `resumeId`。成功 `201`：`{"url":"/uploads/avatars/<现有文件名>.avatar?v=550e8400-e29b-41d4-a716-446655440000"}`；示例失败 `409`：`{"error":"avatar image belongs to another resume"}`。仅 `url` 值变化，不改 JSON 结构。
- `POST /api/resumes`、`PUT /api/resumes/:id` 及对应的 `POST /api/v1/agent/resumes`、`PUT /api/v1/agent/resumes/:id`：保存简历时允许 `content.profile.avatarUrl` 使用上述带版本格式，仍校验 `avatarStorageKey` 对应的当前用户图片路径。成功仍返回既有简历对象（创建 `201`、更新 `200`），其中 `content.profile.avatarUrl` 为提交的 URL；失败 `400`（例如图片路径不匹配）保留各路由既有头像绑定校验错误及响应结构。
- `GET /uploads/avatars/:filename`：路径和行为不变，`v` 用于区分浏览器缓存，不代表可独立读取的历史图片版本。

## 验收

1. 在隔离环境复现同一个 `key` 连续上传两张不同图片。修复后比较 URL 和实际图片内容，验证版本不同、存储键不变。
2. 验证上传后编辑器及模板预览更新，自动保存后刷新仍显示新图；旧 URL 可读可保存，其他用户的路径和非法版本参数被拒绝。
3. 验证上传中修改文字不会丢失，切换草稿后旧上传不会改写当前草稿；构建后端和前端，不提交临时测试文件。
