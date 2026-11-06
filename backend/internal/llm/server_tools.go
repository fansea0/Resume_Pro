package llm

import (
	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/components/model"
	"github.com/openai/openai-go/v3/responses"
)

// WithWebSearchServerTool 返回声明 Responses 服务端 web_search 工具的调用选项。
// 参见 https://platform.minimax.cn/docs/guides/server-tools：服务端工具由上游在
// 单次请求内自动执行检索并继续生成，调用方无需回传工具结果，直接读取最终文本。
// 仅对 agenticopenai Responses 模型生效（Chat Completions 链路不支持）。
func WithWebSearchServerTool() model.Option {
	return agenticopenai.WithResponsesServerTools([]*agenticopenai.ResponsesServerToolConfig{
		{WebSearch: &responses.WebSearchToolParam{Type: responses.WebSearchToolTypeWebSearch}},
	})
}

// WebSearchCallOptions 在开启联网搜索时返回需追加到每次生题调用的选项，关闭时返回 nil。
func WebSearchCallOptions(enabled bool) []model.Option {
	if !enabled {
		return nil
	}
	return []model.Option{WithWebSearchServerTool()}
}
