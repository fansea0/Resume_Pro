package httpapi

import (
	"encoding/json"
	"regexp"
)

var (
	agentPrivateKeyPattern = regexp.MustCompile(`-----BEGIN(?: [A-Z0-9]+)* PRIVATE KEY-----`)
	agentAPITokenPattern   = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:sk|rk)-[A-Za-z0-9_-]{20,}`)
	agentAPIKeyPattern     = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])rpa_[0-9a-fA-F]{12}_[A-Za-z0-9_-]+`)
)

// containsAgentSensitiveContent checks decoded resume values and target-job text.
// Keeping this policy on the Agent write path avoids changing browser behavior.
func containsAgentSensitiveContent(value any) bool {
	switch value := value.(type) {
	case string:
		return agentPrivateKeyPattern.MatchString(value) || agentAPITokenPattern.MatchString(value) || agentAPIKeyPattern.MatchString(value)
	case map[string]any:
		for key, item := range value {
			if containsAgentSensitiveContent(key) || containsAgentSensitiveContent(item) {
				return true
			}
		}
	case []any:
		for _, item := range value {
			if containsAgentSensitiveContent(item) {
				return true
			}
		}
	}
	return false
}

func containsAgentSensitiveResumeContent(raw json.RawMessage) bool {
	var content any
	return json.Unmarshal(raw, &content) == nil && containsAgentSensitiveContent(content)
}
