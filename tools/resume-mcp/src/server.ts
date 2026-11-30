import { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { ResumeAgentApiError, ResumeAgentClient } from './client.js';
import {
  createResumeInputSchema,
  expectedUpdatedAtSchema,
  idSchema,
  resumeWriteInputShape,
  targetJobWriteInputShape,
  updateResumeInputSchema,
} from './schemas.js';

const safetyRules = '操作纪律：先读取再写入；只依据用户材料与已读取记录，不得编造；写入后必须重新读取核对；不得删除任何数据。';

function jsonResult(value: unknown) {
  return {
    content: [{ type: 'text' as const, text: JSON.stringify(value, null, 2) }],
  };
}

function errorResult(error: unknown) {
  const payload = error instanceof ResumeAgentApiError
    ? error.toJSON()
    : { error: error instanceof Error ? error.message : 'unknown error' };
  return {
    isError: true,
    content: [{ type: 'text' as const, text: JSON.stringify(payload, null, 2) }],
  };
}

async function main(): Promise<void> {
  const client = new ResumeAgentClient({ apiKey: process.env.RESUME_AGENT_API_KEY ?? '' });
  const server = new McpServer({ name: 'resume-mcp', version: '1.0.0' });

  server.registerTool('list_resumes', {
    description: `列出当前账号的简历。创建简历前先调用本工具确认现有记录，避免重复创建。${safetyRules}`,
    inputSchema: {},
  }, async () => {
    try {
      return jsonResult(await client.listResumes());
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('get_resume', {
    description: `按 ID 读取完整简历，用于更新前获取最新 updatedAt，以及创建/更新后的写后核对。content 通常是 JSON 字符串，需要解析后核对。${safetyRules}`,
    inputSchema: { id: idSchema },
  }, async ({ id }) => {
    try {
      return jsonResult(await client.getResume(id));
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('create_resume', {
    description: `创建完整简历。创建前必须先调用 list_resumes；content 必须是 schemaVersion: 2 的完整 ResumeDocument，且 content.title/templateId 与顶层参数一致。创建成功后必须调用 get_resume 核对 ID、标题、模板、content 和 updatedAt。${safetyRules}`,
    inputSchema: resumeWriteInputShape,
  }, async (input) => {
    try {
      return jsonResult(await client.createResume(createResumeInputSchema.parse(input)));
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('update_resume', {
    description: `更新指定简历。更新前必须调用 get_resume 读取最新记录，并把该记录的 updatedAt 原值作为 expectedUpdatedAt；content 必须是 schemaVersion: 2 的完整 ResumeDocument，且 content.title/templateId 与顶层参数一致。遇到版本冲突时停止覆盖，重新读取、核对差异并重新确认。更新成功后必须再次调用 get_resume 核对。${safetyRules}`,
    inputSchema: {
      ...resumeWriteInputShape,
      id: idSchema,
      expectedUpdatedAt: expectedUpdatedAtSchema.describe('必须使用刚从 get_resume 读取到的 updatedAt 原值，不得自行编造。'),
    },
  }, async (input) => {
    try {
      return jsonResult(await client.updateResume(updateResumeInputSchema.parse(input)));
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('list_target_jobs', {
    description: `列出当前账号的目标岗位，用于创建前查重、更新前读取最新 updatedAt，以及创建/更新后的写后核对。${safetyRules}`,
    inputSchema: {},
  }, async () => {
    try {
      return jsonResult(await client.listTargetJobs());
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('create_target_job', {
    description: `创建目标岗位。创建前必须先调用 list_target_jobs 确认没有重复记录；只保存用户明确提供的公司、职位和要求。创建成功后必须再次调用 list_target_jobs 核对。${safetyRules}`,
    inputSchema: targetJobWriteInputShape,
  }, async (input) => {
    try {
      return jsonResult(await client.createTargetJob(input));
    } catch (error) {
      return errorResult(error);
    }
  });

  server.registerTool('update_target_job', {
    description: `更新指定目标岗位。更新前必须调用 list_target_jobs 找到记录，并把其 updatedAt 原值作为 expectedUpdatedAt。遇到版本冲突时停止覆盖，重新读取、核对差异并重新确认。更新成功后必须再次调用 list_target_jobs 核对。${safetyRules}`,
    inputSchema: {
      ...targetJobWriteInputShape,
      id: idSchema,
      expectedUpdatedAt: expectedUpdatedAtSchema.describe('必须使用刚从 list_target_jobs 读取到的 updatedAt 原值，不得自行编造。'),
    },
  }, async (input) => {
    try {
      return jsonResult(await client.updateTargetJob(input));
    } catch (error) {
      return errorResult(error);
    }
  });

  const transport = new StdioServerTransport();
  await server.connect(transport);
}

main().catch((error: unknown) => {
  console.error(`resume-mcp: ${error instanceof Error ? error.message : 'failed to start'}`);
  process.exitCode = 1;
});
