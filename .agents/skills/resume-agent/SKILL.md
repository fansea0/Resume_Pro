---
name: resume-agent
description: Operate Resume Pro through the local resume-mcp server to inspect, create, and update resumes and target jobs with verified source material. Use whenever the user asks to list, read, save, revise, tailor, or synchronize resumes/target jobs through MCP, mentions resume-mcp, or wants an agent to safely modify persisted resume data.
---

# Resume Agent

Use the `resume-mcp` stdio server for persisted resume operations. Treat the authenticated backend account as the source of truth and keep every mutation traceable, conflict-safe, and verifiable.

## When to use this skill

Use this workflow for requests such as:

- “列出我保存的简历” or “读取简历 12”。
- “把这段真实经历保存为新简历” or “更新简历 12 的项目描述”。
- “保存/修改目标岗位要求” or “根据目标岗位调整已有简历”。
- Any multi-step resume update where source accuracy, optimistic locking, or post-write verification matters.

Do not use this skill for preview-only writing when the user has not authorized persistence, template design work, or backend/frontend implementation.

## Environment and startup

The MCP server is configured in `.mcp.json` and runs with:

```bash
cd tools/resume-mcp
npm install
npm run build
npm start
```

Before launching Qoder/Agent, set the API key in that terminal's process environment so the MCP stdio child inherits it. For example, in zsh/bash:

```bash
printf 'RESUME_AGENT_API_KEY: '
read -r -s RESUME_AGENT_API_KEY
export RESUME_AGENT_API_KEY
printf '\n'
# Then start Qoder/Agent from this same shell.
```

- `RESUME_AGENT_BASE_URL`: configured in `.mcp.json`, defaults to `http://127.0.0.1:8080`.
- `RESUME_AGENT_API_KEY`: required bearer token, inherited from the environment. Do not put it in `.mcp.json`.

Never print, copy into chat, commit, or include the API key in `sourceSummary`, `changeSummary`, resume content, logs, or error reports. Do not commit real values to any configuration file. If authentication fails, ask the user to fix the local MCP environment rather than requesting the secret.

## Core workflow

1. Confirm the user's intent and persistence authority. Creating or updating is a write; do not do it for a preview-only request.
2. Read before writing:
   - Call `list_resumes` before creating or when locating a resume.
   - Call `get_resume` immediately before updating a resume.
   - Call `list_target_jobs` before creating, updating, or locating a target job.
3. Build or revise the complete `ResumeDocument` with `schemaVersion: 2`. The top-level `title` and `templateId` must match `content.title` and `content.templateId`.
4. For an update, copy `expectedUpdatedAt` exactly from the record just read. Never invent or increment a timestamp.
5. Supply both summaries:
   - `sourceSummary`: the factual basis, such as user-provided materials, the source resume ID, and when it was read.
   - `changeSummary`: what was added, changed, or intentionally preserved.
6. Invoke the appropriate write tool once for the logical operation.
7. Verify after writing:
   - Resume: call `get_resume` and compare ID, title, template ID, parsed `content`, and returned `updatedAt`.
   - Target job: call `list_target_jobs` and compare the target record.
8. Report success only after verification. Otherwise state that persistence is unconfirmed and include the backend `error` and HTTP `status` returned by the tool.

## Source and summary rules

- Use only user-supplied facts and records read through MCP. Do not fabricate employers, dates, credentials, technologies, metrics, target-job requirements, IDs, or timestamps.
- Preserve facts while improving clarity. If a material fact is missing, leave it out when optional or ask the user; do not fill gaps with plausible-sounding claims.
- Keep `sourceSummary` concise but auditable. Example: `依据用户 2026-11-30 提供的工作经历，以及 get_resume(12) 于 2026-11-30 读取的内容。`
- Keep `changeSummary` specific. Example: `更新项目经历的两条成果，保留原公司、职位和时间。`

## Idempotency and uncertain outcomes

- Every `POST`/`PUT` call made by the server generates one `Idempotency-Key`. Network retries inside that call reuse the same key.
- Do not split one logical write into duplicate tool calls, and do not issue a second create because a response was slow or unclear.
- If the MCP call itself times out or the process disconnects, first read the affected list/record to determine whether the mutation persisted. Only retry when you can establish that it did not; a new tool invocation may use a new idempotency key.
- HTTP `5xx` responses are not retried automatically because a write may already have committed. Read the affected list/record first to confirm the persisted state before deciding whether another write is safe.

## Version conflicts

If a write returns HTTP `409` or another version-conflict error:

1. Stop; do not repeatedly resubmit or force overwrite.
2. Read the latest resume or target-job list again.
3. Compare the latest record with the user's intended change.
4. Explain the conflict and ask for confirmation if the newer data affects the change.
5. Rebuild the full payload from the latest record and use its new `updatedAt` as `expectedUpdatedAt`.

## Verification and errors

- Backend `content` may be a JSON string. Parse it before comparing with the submitted document.
- A successful HTTP response is not enough; confirm the persisted record with a separate read.
- Preserve the tool's backend `error` and HTTP `status` when reporting failures. Do not replace them with a generic “保存失败”.
- Never expose secrets while debugging authentication, network, or MCP startup issues.

## Hard boundaries

- Do not delete resumes, target jobs, or any other records. This MCP server intentionally exposes no delete tool; never bypass it with a direct `DELETE`.
- Do not fabricate source material, summaries, versions, IDs, or verification results.
- Do not leak `RESUME_AGENT_API_KEY`, Authorization headers, cookies, tokens, or other credentials.
- Do not claim a write succeeded until a post-write read confirms the persisted state.
