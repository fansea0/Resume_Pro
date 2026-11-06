package interview

import (
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

// buildGradingMessages rebuilds the current question's conversation from the
// immutable question rows. The initial system/context prefix is deliberately
// kept identical to the first-answer request; every later turn is appended.
//
// TODO: interview_questions currently stores parsed grade/follow-up fields, not
// the model's raw assistant message. The assistant JSON below is therefore a
// stable canonical reconstruction, not byte-for-byte recovery of the original
// model output. Persist raw request/response messages if exact replay is
// required for provider prompt-cache diagnostics.
func buildGradingMessages(system string, context gradingContext, chain []Question, current Question, answer string) ([]*schema.AgenticMessage, error) {
	contextJSON, err := json.Marshal(context)
	if err != nil {
		return nil, fmt.Errorf("interview: marshal grading context: %w", err)
	}

	messages := []*schema.AgenticMessage{
		schema.SystemAgenticMessage(system),
		schema.UserAgenticMessage(string(contextJSON)),
	}
	for i, turn := range chain {
		if turn.ID == current.ID {
			break
		}
		if turn.UserAnswer == "" {
			continue
		}
		messages = append(messages, schema.UserAgenticMessage(turn.UserAnswer))
		followUp := ""
		if i+1 < len(chain) {
			followUp = chain[i+1].Question
		}
		messages = append(messages, assistantAgenticMessage(marshalGradeResult(turn.Grade, followUp)))
	}
	messages = append(messages, schema.UserAgenticMessage(answer))
	return messages, nil
}

func marshalGradeResult(grade, followUp string) string {
	// json.Marshal gives a deterministic compact representation: stable field
	// order follows the struct, and no incidental whitespace is introduced.
	b, _ := json.Marshal(struct {
		Grade    string `json:"grade"`
		FollowUp string `json:"followUp"`
	}{Grade: grade, FollowUp: followUp})
	return string(b)
}
