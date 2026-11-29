package agent

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

// ChatMessage is a type alias for Message so callers using either name stay interoperable.
type ChatMessage = Message

// DefaultMaxContextTokens is the default token budget before automatic context compaction triggers.
// Leaves generous headroom below standard 128k context windows for system prompt, tools, and output tokens.
const DefaultMaxContextTokens = 96000

// DefaultMaxConsecutiveCompactions is the circuit-breaker ceiling for consecutive compactions without progress.
const DefaultMaxConsecutiveCompactions = 3

const (
	compactionMinKeepGroups    = 2
	compactionMaxDigestItem    = 220
	preservedSkillPromptHeader = "[已启用攻防技能保留 / Active Skills Preserved]\n"
)

// IsContextLengthError reports whether err indicates the LLM provider rejected
// the request because the prompt/context exceeded its token limit.
func IsContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"context_length_exceeded",
		"prompt is too long",
		"prompt too long",
		"maximum context length",
		"too many tokens",
		"input exceeds",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// CompactionBreaker prevents infinite compaction loops by capping the number of
// consecutive compactions without a clean non-compacted turn.
type CompactionBreaker struct {
	mu               sync.Mutex
	maxConsecutive   int
	consecutiveCount int
}

// NewCompactionBreaker constructs a CompactionBreaker with maxConsecutive limit
// (defaults to DefaultMaxConsecutiveCompactions when <= 0).
func NewCompactionBreaker(maxConsecutive int) *CompactionBreaker {
	if maxConsecutive <= 0 {
		maxConsecutive = DefaultMaxConsecutiveCompactions
	}
	return &CompactionBreaker{
		maxConsecutive: maxConsecutive,
	}
}

// Allow reports whether another compaction is permitted before the breaker trips.
func (b *CompactionBreaker) Allow() bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.consecutiveCount < b.maxConsecutive
}

// RecordCompaction increments the consecutive compaction counter and reports
// whether the breaker has now reached or exceeded its limit (tripped).
func (b *CompactionBreaker) RecordCompaction() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consecutiveCount++
	return b.consecutiveCount >= b.maxConsecutive
}

// RecordSuccess resets the consecutive compaction counter after a clean non-compacted turn.
func (b *CompactionBreaker) RecordSuccess() {
	b.Reset()
}

// Reset clears the consecutive compaction counter.
func (b *CompactionBreaker) Reset() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.consecutiveCount = 0
	b.mu.Unlock()
}

// Tripped reports whether the breaker has tripped and is blocking further compactions.
func (b *CompactionBreaker) Tripped() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.consecutiveCount >= b.maxConsecutive
}

// Count returns the current consecutive compaction count.
func (b *CompactionBreaker) Count() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.consecutiveCount
}

// EstimateTextTokens estimates token count for a string (conservative heuristic:
// CJK/non-ASCII runes ~1.5 chars/token, ASCII ~4 chars/token).
func EstimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	var asciiChars, nonASCIIRunes int
	for _, r := range s {
		if r < 128 {
			asciiChars++
		} else {
			nonASCIIRunes++
		}
	}
	tokens := (asciiChars+3)/4 + (nonASCIIRunes*2+2)/3
	if tokens < 1 {
		return 1
	}
	return tokens
}

// EstimateMessageTokens estimates the token footprint of a single ChatMessage.
func EstimateMessageTokens(m ChatMessage) int {
	tokens := 6 // role & framing overhead
	tokens += EstimateTextTokens(m.Content)
	tokens += EstimateTextTokens(m.ReasoningContent)
	tokens += EstimateTextTokens(m.Name)
	for _, tc := range m.ToolCalls {
		tokens += 8
		tokens += EstimateTextTokens(tc.Name)
		tokens += EstimateTextTokens(tc.Arguments)
	}
	return tokens
}

// EstimateMessagesTokens returns the total estimated tokens across a slice of messages.
func EstimateMessagesTokens(msgs []ChatMessage) int {
	total := 0
	for _, m := range msgs {
		total += EstimateMessageTokens(m)
	}
	return total
}

// CompactMessages estimates token usage for msgs and, when exceeding maxContextTokens,
// folds older middle turns (especially bulky tool outputs) into a structured Chinese digest
// while always preserving leading system prompts, the initial user task/constraints message,
// and the most recent complete turn groups (keeping assistant tool_calls paired with tool results).
func CompactMessages(msgs []ChatMessage, maxContextTokens int) ([]ChatMessage, bool) {
	return CompactMessagesWithSkills(msgs, maxContextTokens, "")
}

// CompactMessagesWithSkills behaves like CompactMessages while also preserving
// standingSkillPrompt verbatim immediately after the compaction boundary so
// active Skill guidance is never lost to summarization or truncation.
func CompactMessagesWithSkills(msgs []ChatMessage, maxContextTokens int, standingSkillPrompt string) ([]ChatMessage, bool) {
	if len(msgs) == 0 {
		return msgs, false
	}
	if maxContextTokens <= 0 {
		maxContextTokens = DefaultMaxContextTokens
	}
	if EstimateMessagesTokens(msgs) <= maxContextTokens {
		return msgs, false
	}

	skillText := strings.TrimSpace(standingSkillPrompt)
	var skillMsg *ChatMessage
	if skillText != "" {
		m := ChatMessage{
			Role:    "user",
			Content: preservedSkillPromptHeader + skillText,
		}
		skillMsg = &m
	}

	// 1. Preserve all leading system messages.
	prefixEnd := 0
	for prefixEnd < len(msgs) && msgs[prefixEnd].Role == "system" {
		prefixEnd++
	}
	// Preserve the initial user message (task goal & constraints) if present.
	if prefixEnd < len(msgs) && msgs[prefixEnd].Role == "user" {
		prefixEnd++
	}

	prefix := make([]ChatMessage, prefixEnd)
	copy(prefix, msgs[:prefixEnd])

	// Filter out previously injected preserved-skill boundary messages from remainder
	// so repeated compactions re-emit a single clean verbatim block at the new boundary.
	rawRemainder := msgs[prefixEnd:]
	remainder := make([]ChatMessage, 0, len(rawRemainder))
	for _, m := range rawRemainder {
		if skillMsg != nil && m.Role == "user" && strings.HasPrefix(m.Content, preservedSkillPromptHeader) {
			continue
		}
		remainder = append(remainder, m)
	}

	if len(remainder) == 0 {
		// Only prefix exists; truncate oversized prefix content if still over budget.
		compacted := truncateOversizedMessages(prefix, maxContextTokens)
		if skillMsg != nil {
			compacted = append(compacted, *skillMsg)
		}
		return EnsureToolCallPairing(compacted), true
	}

	// 2. Group remainder into atomic turn groups so assistant tool_calls are never split from their tool results.
	groups := groupAtomicTurns(remainder)
	if len(groups) <= 1 {
		out := make([]ChatMessage, 0, len(prefix)+1+len(remainder))
		out = append(out, prefix...)
		if skillMsg != nil {
			out = append(out, *skillMsg)
		}
		out = append(out, remainder...)
		out = truncateOversizedMessages(out, maxContextTokens)
		return EnsureToolCallPairing(out), true
	}

	// 3. Determine how many recent turn groups to keep while staying within budget.
	prefixTokens := EstimateMessagesTokens(prefix)
	skillTokens := 0
	if skillMsg != nil {
		skillTokens = EstimateMessageTokens(*skillMsg)
	}
	// Reserve budget for the digest message (~600 tokens) and verbatim skill guidance.
	targetRecentBudget := maxContextTokens - prefixTokens - skillTokens - 600
	if targetRecentBudget < maxContextTokens/4 {
		targetRecentBudget = maxContextTokens / 4
	}

	keepFrom := len(groups)
	recentTokens := 0
	for i := len(groups) - 1; i >= 0; i-- {
		gt := EstimateMessagesTokens(groups[i])
		keptCount := len(groups) - keepFrom
		if keptCount >= compactionMinKeepGroups && recentTokens+gt > targetRecentBudget {
			break
		}
		// Even for the first group we must keep at least the latest turn group.
		if keptCount >= 1 && recentTokens+gt > maxContextTokens-prefixTokens-skillTokens-200 {
			break
		}
		recentTokens += gt
		keepFrom = i
	}

	// If nothing can be folded (keepFrom == 0), fold at least the oldest group when there are >= 2 groups.
	if keepFrom == 0 && len(groups) >= 2 {
		keepFrom = 1
	}

	var foldedMsgs []ChatMessage
	for i := 0; i < keepFrom; i++ {
		foldedMsgs = append(foldedMsgs, groups[i]...)
	}

	var recentMsgs []ChatMessage
	for i := keepFrom; i < len(groups); i++ {
		recentMsgs = append(recentMsgs, groups[i]...)
	}

	// 4. Build structured Chinese digest for folded turns, preserving active skills verbatim right after boundary.
	out := make([]ChatMessage, 0, len(prefix)+2+len(recentMsgs))
	out = append(out, prefix...)
	if len(foldedMsgs) > 0 {
		digest := buildChineseCompactionDigest(foldedMsgs, keepFrom)
		out = append(out, ChatMessage{
			Role:    "user",
			Content: digest,
		})
	}
	if skillMsg != nil {
		out = append(out, *skillMsg)
	}
	protectEnd := len(out)
	out = append(out, recentMsgs...)

	// 5. Final safety pass: if still above budget (e.g. a single huge tool output in recent turns),
	// truncate oversized tool outputs while preserving system prompt, initial user message, digest, and skills.
	if EstimateMessagesTokens(out) > maxContextTokens {
		out = truncateOversizedToolOutputs(out, protectEnd, maxContextTokens)
	}

	return EnsureToolCallPairing(out), true
}

// groupAtomicTurns groups messages so an assistant message with ToolCalls stays attached
// to all immediately following "tool" messages.
func groupAtomicTurns(msgs []ChatMessage) [][]ChatMessage {
	var groups [][]ChatMessage
	for i := 0; i < len(msgs); {
		m := msgs[i]
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			j := i + 1
			for j < len(msgs) && msgs[j].Role == "tool" {
				j++
			}
			grp := make([]ChatMessage, j-i)
			copy(grp, msgs[i:j])
			groups = append(groups, grp)
			i = j
			continue
		}
		groups = append(groups, []ChatMessage{m})
		i++
	}
	return groups
}

func buildChineseCompactionDigest(folded []ChatMessage, foldedGroups int) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("[历史探索上下文摘要] 以下为自动压缩的早期 %d 轮交互（共 %d 条消息），请基于已发现的线索继续执行，避免重复无效探测：\n", foldedGroups, len(folded)))

	toolCounts := make(map[string]int)
	var toolOrder []string
	var highlights []string

	for _, m := range folded {
		switch m.Role {
		case "assistant":
			if len(m.ToolCalls) > 0 {
				names := make([]string, 0, len(m.ToolCalls))
				for _, tc := range m.ToolCalls {
					name := strings.TrimSpace(tc.Name)
					if name == "" {
						name = "unknown_tool"
					}
					if _, seen := toolCounts[name]; !seen {
						toolOrder = append(toolOrder, name)
					}
					toolCounts[name]++
					names = append(names, name)
				}
				if txt := compactSnippet(m.Content, 100); txt != "" {
					highlights = append(highlights, fmt.Sprintf("- 助手决策（调用 %s）：%s", strings.Join(names, ", "), txt))
				}
			} else if txt := compactSnippet(m.Content, compactionMaxDigestItem); txt != "" {
				highlights = append(highlights, fmt.Sprintf("- 助手结论：%s", txt))
			}
		case "tool":
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = "tool"
			}
			if txt := compactSnippet(m.Content, compactionMaxDigestItem); txt != "" {
				highlights = append(highlights, fmt.Sprintf("- 工具输出 [%s]：%s", name, txt))
			}
		case "user":
			if txt := compactSnippet(m.Content, compactionMaxDigestItem); txt != "" {
				highlights = append(highlights, fmt.Sprintf("- 补充指令：%s", txt))
			}
		}
	}

	if len(toolOrder) > 0 {
		parts := make([]string, 0, len(toolOrder))
		for _, name := range toolOrder {
			parts = append(parts, fmt.Sprintf("%s×%d", name, toolCounts[name]))
		}
		sb.WriteString("已执行工具统计：" + strings.Join(parts, "、") + "\n")
	}

	const maxHighlights = 16
	if len(highlights) > maxHighlights {
		omitted := len(highlights) - maxHighlights
		// Keep earliest 4 and latest 12 highlights for continuity.
		kept := make([]string, 0, maxHighlights+1)
		kept = append(kept, highlights[:4]...)
		kept = append(kept, fmt.Sprintf("- ……（中间省略 %d 条历史工具输出摘要）……", omitted))
		kept = append(kept, highlights[len(highlights)-12:]...)
		highlights = kept
	}
	for _, h := range highlights {
		sb.WriteString(h)
		sb.WriteByte('\n')
	}
	return strings.TrimSpace(sb.String())
}

func truncateOversizedToolOutputs(msgs []ChatMessage, protectPrefix int, maxContextTokens int) []ChatMessage {
	out := make([]ChatMessage, len(msgs))
	copy(out, msgs)

	// Progressively shrink bulky tool outputs (and very large non-protected messages) until under budget.
	for _, maxChars := range []int{2000, 800, 300} {
		if EstimateMessagesTokens(out) <= maxContextTokens {
			break
		}
		for i := protectPrefix; i < len(out); i++ {
			if out[i].Role == "tool" && utf8.RuneCountInString(out[i].Content) > maxChars {
				out[i].Content = truncateRunes(out[i].Content, maxChars) + "\n...[工具输出已截断以控制上下文窗口]"
			}
		}
	}
	return out
}

func truncateOversizedMessages(msgs []ChatMessage, maxContextTokens int) []ChatMessage {
	out := make([]ChatMessage, len(msgs))
	copy(out, msgs)
	for _, maxChars := range []int{4000, 1500, 600} {
		if EstimateMessagesTokens(out) <= maxContextTokens {
			break
		}
		for i := range out {
			if out[i].Role == "system" || strings.HasPrefix(out[i].Content, preservedSkillPromptHeader) {
				continue
			}
			if utf8.RuneCountInString(out[i].Content) > maxChars {
				out[i].Content = truncateRunes(out[i].Content, maxChars) + "\n...[内容已截断以控制上下文窗口]"
			}
		}
	}
	return out
}

func compactSnippet(s string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if cleaned == "" {
		return ""
	}
	if utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	return truncateRunes(cleaned, maxRunes) + "…"
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
