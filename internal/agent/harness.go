package agent

import (
	"context"
	"sync"
)

const abortedToolResultContent = `{"status":"aborted","error":"工具执行已中止或被拒绝"}`

// ExecuteToolCallsBatch executes a batch of tool calls by grouping contiguous
// read-only calls to run concurrently via sync.WaitGroup while running mutating
// calls strictly serially. Results are always returned in the exact original
// index/order of calls.
//
// Fail-closed: if isReadOnlyFn is nil, all calls are treated as mutating (serial).
func ExecuteToolCallsBatch[T any](
	ctx context.Context,
	calls []ToolCall,
	isReadOnlyFn func(ToolCall) bool,
	execFn func(context.Context, ToolCall) T,
) []T {
	if len(calls) == 0 {
		return nil
	}
	results := make([]T, len(calls))

	isRO := func(tc ToolCall) bool {
		if isReadOnlyFn == nil {
			return false
		}
		return isReadOnlyFn(tc)
	}

	for i := 0; i < len(calls); {
		if !isRO(calls[i]) {
			results[i] = execFn(ctx, calls[i])
			i++
			continue
		}

		// Find the contiguous run of read-only tool calls [i, j).
		j := i + 1
		for j < len(calls) && isRO(calls[j]) {
			j++
		}

		if j-i == 1 {
			results[i] = execFn(ctx, calls[i])
			i = j
			continue
		}

		var wg sync.WaitGroup
		wg.Add(j - i)
		for idx := i; idx < j; idx++ {
			go func(pos int, tc ToolCall) {
				defer wg.Done()
				results[pos] = execFn(ctx, tc)
			}(idx, calls[idx])
		}
		wg.Wait()
		i = j
	}

	return results
}

// EnsureToolCallPairing scans assistant messages containing ToolCalls and
// verifies that every ToolCall.ID has a matching role="tool" reply immediately
// following. For any missing tool_call_id (for example due to cancellation,
// abort, or panic recovery), it synthesizes an aborted tool result message so
// Anthropic/OpenAI APIs never reject the transcript with HTTP 400 dangling
// tool_use errors.
func EnsureToolCallPairing(msgs []ChatMessage) []ChatMessage {
	if len(msgs) == 0 {
		return msgs
	}

	out := make([]ChatMessage, 0, len(msgs))
	for i := 0; i < len(msgs); {
		m := msgs[i]
		out = append(out, m)

		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			j := i + 1
			seen := make(map[string]bool, len(m.ToolCalls))
			for j < len(msgs) && msgs[j].Role == "tool" {
				out = append(out, msgs[j])
				if msgs[j].ToolCallID != "" {
					seen[msgs[j].ToolCallID] = true
				}
				j++
			}
			for _, tc := range m.ToolCalls {
				if tc.ID == "" || seen[tc.ID] {
					continue
				}
				out = append(out, ChatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    abortedToolResultContent,
				})
				seen[tc.ID] = true
			}
			i = j
			continue
		}

		i++
	}
	return out
}
