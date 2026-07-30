package llm

import (
	"testing"

	"mewcode/internal/prompt"
)

func TestRequestSystemPromptOverride(t *testing.T) {
	t.Parallel()
	if got := requestSystemPrompt(StreamRequest{}); got != prompt.SystemPrompt {
		t.Fatal("普通请求未使用默认 System Prompt")
	}
	if got := requestSystemPrompt(StreamRequest{SystemPrompt: "compact"}); got != "compact" {
		t.Fatalf("System Prompt override = %q", got)
	}
}
