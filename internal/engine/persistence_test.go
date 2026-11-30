package engine

import (
	"context"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

func TestManagerPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// 1. Create manager with DataDir, add LLM profile (with APIKey), settings, and a task.
	m1 := NewManager(ManagerConfig{DataDir: dir})
	prof, err := m1.LLMPool().UpsertProfile(agent.LLMProfile{
		Name:            "DeepSeek Dev",
		Provider:        agent.ProviderOpenAI,
		BaseURL:         "https://api.deepseek.com",
		APIKey:          "sk-persist-secret-123456",
		Model:           "deepseek-chat",
		ReasoningEffort: agent.ReasoningEffortDefault,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("UpsertProfile: %v", err)
	}
	m1.LLMPool().ActivateProfile(prof.ID)

	settings := m1.GetSettings()
	settings.RequestProxyURL = "http://127.0.0.1:8082"
	m1.SetSettings(settings)

	task, err := m1.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:  "https://example.com/register",
		Authorized: true,
		Note:       "持久化验证任务",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Flush and close.
	m1.Close()

	// 2. Restart a brand-new Manager pointing to the same DataDir.
	m2 := NewManager(ManagerConfig{DataDir: dir})
	defer m2.Close()

	gotProf, ok := m2.LLMPool().GetProfile(prof.ID)
	if !ok {
		t.Fatalf("expected persisted LLM profile %s to be restored", prof.ID)
	}
	if gotProf.APIKey != "sk-persist-secret-123456" {
		t.Fatalf("expected raw API key restored, got %q", gotProf.APIKey)
	}
	if m2.LLMPool().GetActiveProfileID() != prof.ID {
		t.Fatalf("expected active profile %s, got %s", prof.ID, m2.LLMPool().GetActiveProfileID())
	}
	if m2.GetSettings().RequestProxyURL != "http://127.0.0.1:8082" {
		t.Fatalf("expected settings restored, got %+v", m2.GetSettings())
	}
	if _, err := m2.GetTask(task.ID); err != nil {
		t.Fatalf("expected persisted task %s to be restored, got err: %v", task.ID, err)
	}
}
