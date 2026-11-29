package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

type reactiveCompactionMockLLM struct {
	mu          sync.Mutex
	calls       int
	seenReqs    []agent.ChatRequest
	failWithPtl int // fail the first N calls with prompt-too-long
}

func (m *reactiveCompactionMockLLM) ChatWithTools(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	cp := req
	cp.Messages = append([]agent.Message(nil), req.Messages...)
	m.seenReqs = append(m.seenReqs, cp)
	if m.calls <= m.failWithPtl {
		return agent.ChatResponse{}, errors.New("anthropic 400: prompt is too long: input exceeds context limit")
	}
	return agent.ChatResponse{Content: "recovered-ok"}, nil
}

func (m *reactiveCompactionMockLLM) TestConnection(context.Context) error { return nil }

func TestChatForRoleReactivePromptTooLongRecoveryAndBreaker(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	mockLLM := &reactiveCompactionMockLLM{failWithPtl: 1}

	runner := &TaskRunner{
		manager:   mgr,
		llmClient: mockLLM,
		task: Task{
			ID: "task_reactive_1",
		},
	}

	// Build a transcript with dangling tool_call_id + bulky history so both pairing and emergency compaction are exercised.
	msgs := []agent.Message{
		{Role: "user", Content: "请测试注册防线频控"},
	}
	for i := 1; i <= 5; i++ {
		msgs = append(msgs,
			agent.Message{
				Role:    "assistant",
				Content: fmt.Sprintf("探测第 %d 轮", i),
				ToolCalls: []agent.ToolCall{
					{ID: fmt.Sprintf("tc_%d", i), Name: "http_probe", Arguments: `{"url":"https://target.example/reg"}`},
				},
			},
			agent.Message{
				Role:       "tool",
				ToolCallID: fmt.Sprintf("tc_%d", i),
				Name:       "http_probe",
				Content:    strings.Repeat(fmt.Sprintf("response-body-%d-", i), 80),
			},
		)
	}
	// Add an assistant message with a dangling (aborted) tool call.
	msgs = append(msgs, agent.Message{
		Role:    "assistant",
		Content: "aborted probe",
		ToolCalls: []agent.ToolCall{
			{ID: "tc_dangling", Name: "http_probe", Arguments: `{}`},
		},
	})

	resp, err := runner.chatForRole(context.Background(), agent.RoleWorker, agent.ChatRequest{
		SystemPrompt: "worker system prompt",
		Messages:     msgs,
	})
	if err != nil {
		t.Fatalf("expected reactive prompt-too-long recovery to succeed, got err=%v", err)
	}
	if resp.Content != "recovered-ok" {
		t.Fatalf("expected recovered-ok, got %q", resp.Content)
	}

	mockLLM.mu.Lock()
	calls := mockLLM.calls
	req1 := mockLLM.seenReqs[0]
	req2 := mockLLM.seenReqs[1]
	mockLLM.mu.Unlock()

	if calls != 2 {
		t.Fatalf("expected exactly 2 LLM calls (initial + 1 emergency retry), got %d", calls)
	}

	// Verify dangling tool_call_id was synthesized BEFORE the first LLM call.
	foundSynthetic := false
	for _, m := range req1.Messages {
		if m.Role == "tool" && m.ToolCallID == "tc_dangling" && strings.Contains(m.Content, `"status":"aborted"`) {
			foundSynthetic = true
			break
		}
	}
	if !foundSynthetic {
		t.Fatal("expected EnsureToolCallPairing to synthesize missing tool reply before LLM call")
	}

	// Verify retry request shrank tokens and preserved active skills verbatim.
	if agent.EstimateMessagesTokens(req2.Messages) >= agent.EstimateMessagesTokens(req1.Messages) {
		t.Fatalf("expected emergency compaction to reduce token count: before=%d after=%d",
			agent.EstimateMessagesTokens(req1.Messages), agent.EstimateMessagesTokens(req2.Messages))
	}
	foundSkill := false
	for _, m := range req2.Messages {
		if strings.Contains(m.Content, "multi_entry_recon") {
			foundSkill = true
			break
		}
	}
	if !foundSkill {
		t.Fatal("expected standing skills to be preserved verbatim after emergency compaction")
	}

	// Now exhaust the CompactionBreaker (3 consecutive compactions without clean success)
	// and verify the 4th prompt-too-long error is NOT retried indefinitely.
	mockFail := &reactiveCompactionMockLLM{failWithPtl: 100}
	runner.llmClient = mockFail
	runner.compactionBreakerFor(agent.RoleWorker).Reset()

	for attempt := 1; attempt <= 4; attempt++ {
		_, _ = runner.chatForRole(context.Background(), agent.RoleWorker, agent.ChatRequest{
			Messages: msgs,
		})
	}
	mockFail.mu.Lock()
	totalCalls := mockFail.calls
	mockFail.mu.Unlock()
	// Attempts 1, 2, 3 each do 1 initial + 1 reactive retry (6 calls); attempt 4 is blocked by tripped breaker (1 call) => 7 calls total.
	if totalCalls != 7 {
		t.Fatalf("expected breaker to stop reactive retries after 3 consecutive compactions (7 total calls), got %d", totalCalls)
	}
}
