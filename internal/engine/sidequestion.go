package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

const sideQASystemPrompt = `你是 GatePilot 注册防线自主红队测试平台的旁路观察助手。
你的职责是严格基于下方提供的「任务实时状态快照」，用简洁、客观、清晰的中文回答用户关于当前任务的提问。
要求：
1. 只能依据快照中的真实数据进行回答，严禁编造快照中不存在的资产、接口、漏洞或结论。
2. 优先直接回应用户关注的问题，并给出关键数字或进展摘要。
3. 若快照中暂无相关信息，请如实说明当前尚未观测到相关结果。`

type sideQASnapshot struct {
	Task           Task
	AssetsCount    int
	AssetNames     []string
	Findings       []Finding
	Broadcasts     []BroadcastItem
}

// AskSideQuestion answers a user question about a task based on a read-only live snapshot
// without mutating or interrupting the running task.
func (m *Manager) AskSideQuestion(ctx context.Context, taskID, question string) (SideQAItem, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return SideQAItem{}, err
	}
	defer release()

	question = strings.TrimSpace(question)
	if question == "" {
		return SideQAItem{}, errors.New("question cannot be empty")
	}
	runner, err := m.getRunner(taskID)
	if err != nil {
		return SideQAItem{}, err
	}

	snap := runner.snapshotForSideQA()
	contextText := formatSideQASnapshot(snap)

	req := agent.ChatRequest{
		SystemPrompt: sideQASystemPrompt,
		Messages: []agent.Message{
			{
				Role:    "user",
				Content: fmt.Sprintf("以下是任务实时状态快照：\n%s\n\n用户提问：%s", contextText, question),
			},
		},
		Temperature: 0.2,
		MaxTokens:   1024,
	}

	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()

	var answer string
	var modelName string

	if override != nil {
		if resp, chatErr := override.ChatWithTools(ctx, req); chatErr == nil && strings.TrimSpace(resp.Content) != "" {
			answer = strings.TrimSpace(resp.Content)
			modelName = "override"
		}
	} else if m.llmPool.HasConfiguredProfile() {
		if resp, prof, chatErr := m.llmPool.ChatForRole(ctx, "side_qa", snap.Task.LLMChain, "", req, nil); chatErr == nil && strings.TrimSpace(resp.Content) != "" {
			answer = strings.TrimSpace(resp.Content)
			modelName = prof.Model
			if modelName == "" {
				modelName = prof.Name
			}
		}
	}

	if answer == "" {
		answer = buildFallbackSideQAAnswer(snap, question)
		modelName = "fallback-snapshot"
	}

	item := SideQAItem{
		ID:        newID("qa"),
		TaskID:    taskID,
		Question:  question,
		Answer:    answer,
		Model:     modelName,
		CreatedAt: time.Now().UTC(),
	}
	runner.appendSideQA(item)
	return item, nil
}

// ListSideQA returns all recorded side-question Q&A items for taskID.
func (m *Manager) ListSideQA(taskID string) []SideQAItem {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return []SideQAItem{}
	}
	return runner.snapshotSideQA()
}

func (r *TaskRunner) snapshotForSideQA() sideQASnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	taskSnap := r.task
	taskSnap.TemplateIDs = slices.Clone(r.task.TemplateIDs)
	taskSnap.AllowedHosts = slices.Clone(r.task.AllowedHosts)
	taskSnap.LLMChain = slices.Clone(r.task.LLMChain)
	taskSnap.Goals = slices.Clone(r.task.Goals)
	taskSnap.TodoList = slices.Clone(r.task.TodoList)

	assetNames := make([]string, 0, min(len(r.assetOrder), 20))
	for _, id := range r.assetOrder {
		if len(assetNames) >= 20 {
			break
		}
		if n, ok := r.assetNodes[id]; ok {
			label := strings.TrimSpace(n.Name)
			if label == "" {
				label = n.ID
			}
			assetNames = append(assetNames, fmt.Sprintf("[%s] %s", n.NodeType, label))
		}
	}

	findings := slices.Clone(r.findings)

	bcStart := 0
	if len(r.broadcasts) > 10 {
		bcStart = len(r.broadcasts) - 10
	}
	broadcasts := slices.Clone(r.broadcasts[bcStart:])

	return sideQASnapshot{
		Task:        taskSnap,
		AssetsCount: len(r.assetOrder),
		AssetNames:  assetNames,
		Findings:    findings,
		Broadcasts:  broadcasts,
	}
}

func (r *TaskRunner) appendSideQA(item SideQAItem) {
	r.sideQAMu.Lock()
	r.sideQA = append(r.sideQA, item)
	if len(r.sideQA) > 100 {
		r.sideQA = r.sideQA[len(r.sideQA)-100:]
	}
	r.sideQAMu.Unlock()
}

func (r *TaskRunner) snapshotSideQA() []SideQAItem {
	r.sideQAMu.RLock()
	defer r.sideQAMu.RUnlock()
	if len(r.sideQA) == 0 {
		return []SideQAItem{}
	}
	return slices.Clone(r.sideQA)
}

func formatSideQASnapshot(snap sideQASnapshot) string {
	var b strings.Builder
	t := snap.Task
	fmt.Fprintf(&b, "- 任务 ID：%s\n", t.ID)
	if t.Company != "" {
		fmt.Fprintf(&b, "- 目标主体：%s\n", t.Company)
	}
	fmt.Fprintf(&b, "- 目标地址：%s\n", t.TargetURL)
	fmt.Fprintf(&b, "- 当前状态：%s", t.Status)
	if t.TerminalReason != "" {
		fmt.Fprintf(&b, "（结束原因：%s）", t.TerminalReason)
	}
	b.WriteString("\n")
	if t.MaxRequests > 0 {
		fmt.Fprintf(&b, "- 请求消耗：已发送 %d / %d 次，防御评分 %d/100\n", t.RequestsUsed, t.MaxRequests, t.Score)
	} else {
		fmt.Fprintf(&b, "- 请求消耗：已发送 %d 次（不限上限），防御评分 %d/100\n", t.RequestsUsed, t.Score)
	}
	if t.WrapupSummary != "" {
		fmt.Fprintf(&b, "- 收口摘要：%s\n", t.WrapupSummary)
	}

	if len(t.Goals) > 0 {
		b.WriteString("\n【测试目标】\n")
		for _, g := range t.Goals {
			fmt.Fprintf(&b, "- %s（%s）\n", g.Title, g.Priority)
		}
	}

	if len(t.TodoList) > 0 {
		b.WriteString("\n【共享任务清单 Todo】\n")
		for _, td := range t.TodoList {
			line := fmt.Sprintf("- [%s] %s", td.Status, td.Title)
			if td.Notes != "" {
				line += " — " + td.Notes
			}
			b.WriteString(line + "\n")
		}
	}

	fmt.Fprintf(&b, "\n【已发现资产】共 %d 个\n", snap.AssetsCount)
	for _, name := range snap.AssetNames {
		fmt.Fprintf(&b, "- %s\n", name)
	}

	fmt.Fprintf(&b, "\n【已确认缺陷】共 %d 项\n", len(snap.Findings))
	if len(snap.Findings) == 0 {
		b.WriteString("- 暂无已确认缺陷\n")
	} else {
		for _, f := range snap.Findings {
			fmt.Fprintf(&b, "- [%s] %s（入口：%s，复测状态：%s）：%s\n",
				strings.ToUpper(f.Severity), f.Title, f.EntryPoint, f.RetestStatus, f.Summary)
		}
	}

	if len(snap.Broadcasts) > 0 {
		b.WriteString("\n【近期全局播报】\n")
		for _, bc := range snap.Broadcasts {
			line := fmt.Sprintf("- [%s/%s] %s", bc.Level, bc.Category, bc.Title)
			if bc.Detail != "" {
				line += "：" + bc.Detail
			}
			b.WriteString(line + "\n")
		}
	}

	return b.String()
}

func buildFallbackSideQAAnswer(snap sideQASnapshot, question string) string {
	t := snap.Task
	doneTodos, inProgTodos, pendingTodos := 0, 0, 0
	for _, td := range t.TodoList {
		switch td.Status {
		case "done":
			doneTodos++
		case "in_progress":
			inProgTodos++
		default:
			pendingTodos++
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "关于「%s」的当前任务实时状态如下（当前未连接 LLM，已基于实时状态快照生成摘要）：\n", question)
	fmt.Fprintf(&b, "- 任务状态：%s，目标：%s，已消耗请求 %d/%d 次，当前防御评分 %d/100。\n",
		t.Status, t.TargetURL, t.RequestsUsed, t.MaxRequests, t.Score)
	fmt.Fprintf(&b, "- 任务清单进展：共 %d 项（已完成 %d、进行中 %d、待处理 %d）。\n",
		len(t.TodoList), doneTodos, inProgTodos, pendingTodos)
	if snap.AssetsCount > 0 {
		preview := snap.AssetNames
		if len(preview) > 5 {
			preview = preview[:5]
		}
		fmt.Fprintf(&b, "- 已发现资产：%d 个（例如：%s）。\n", snap.AssetsCount, strings.Join(preview, "、"))
	} else {
		b.WriteString("- 已发现资产：0 个。\n")
	}
	if len(snap.Findings) > 0 {
		titles := make([]string, 0, min(len(snap.Findings), 5))
		for i := 0; i < len(snap.Findings) && i < 5; i++ {
			titles = append(titles, fmt.Sprintf("[%s] %s", strings.ToUpper(snap.Findings[i].Severity), snap.Findings[i].Title))
		}
		fmt.Fprintf(&b, "- 已确认缺陷：%d 项（%s）。\n", len(snap.Findings), strings.Join(titles, "；"))
	} else {
		b.WriteString("- 已确认缺陷：暂无。\n")
	}
	if len(snap.Broadcasts) > 0 {
		last := snap.Broadcasts[len(snap.Broadcasts)-1]
		fmt.Fprintf(&b, "- 最新动态：%s", last.Title)
		if last.Detail != "" {
			fmt.Fprintf(&b, "（%s）", last.Detail)
		}
		b.WriteString("。\n")
	}
	if t.WrapupSummary != "" {
		fmt.Fprintf(&b, "- 收口摘要：%s\n", t.WrapupSummary)
	}
	return strings.TrimSpace(b.String())
}
