package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

func TestTaskDeleteHTTPEndpoints(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	store := db.NewMemStore()
	srv := New(config.Config{Env: "test", TaskDeleteDrainTimeoutSec: 2}, store)
	defer srv.Engine().Close()

	// Create 3 tasks: one for preserve-conversation delete, one active (running), one for batch delete.
	t1, err := srv.Engine().CreateTask(context.Background(), engine.CreateTaskRequest{
		TargetURL:  "https://conv.example.com/login",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	if _, err := srv.Engine().ChatWithMainAgent(context.Background(), t1.ID, "保留这段对话"); err != nil {
		t.Fatalf("ChatWithMainAgent t1: %v", err)
	}

	t2, err := srv.Engine().CreateTask(context.Background(), engine.CreateTaskRequest{
		TargetURL:  "https://batch1.example.com/login",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}

	t3, err := srv.Engine().CreateTask(context.Background(), engine.CreateTaskRequest{
		TargetURL:  "https://batch2.example.com/login",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t3: %v", err)
	}

	// 1. GET /api/v1/tasks/{id}/delete-preview
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+t1.ID+"/delete-preview", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var prev apiTaskDeletePreview
	if err := json.Unmarshal(rec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if prev.ConversationsCount < 2 {
		t.Fatalf("expected >= 2 conversations in preview, got %+v", prev)
	}

	// 2. DELETE /api/v1/tasks/{id} preserving conversations
	body := bytes.NewBufferString(`{"delete_conversations":false,"delete_traces":true}`)
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/tasks/"+t1.ID, body)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete t1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var delRes engine.DeleteTaskResult
	if err := json.Unmarshal(rec.Body.Bytes(), &delRes); err != nil {
		t.Fatalf("decode delete result: %v", err)
	}
	if delRes.AlreadyDeleted || delRes.Counts.ConversationsDetached < 2 {
		t.Fatalf("unexpected delete result: %+v", delRes)
	}

	// 3. GET /api/v1/conversations?detached_only=true&source_task_id=t1.ID
	req = httptest.NewRequest(http.MethodGet, "/api/v1/conversations?detached_only=true&source_task_id="+t1.ID, nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list conversations status=%d body=%s", rec.Code, rec.Body.String())
	}
	var convResp struct {
		Items []db.ConversationMessageRecord `json:"items"`
		Total int                            `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &convResp); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	if convResp.Total < 2 {
		t.Fatalf("expected >= 2 detached conversations, got %+v", convResp)
	}

	// 4. Idempotent DELETE on already-deleted t1 returns 200 with already_deleted=true.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/tasks/"+t1.ID, nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var idemRes engine.DeleteTaskResult
	_ = json.Unmarshal(rec.Body.Bytes(), &idemRes)
	if !idemRes.AlreadyDeleted {
		t.Fatalf("expected already_deleted=true, got %+v", idemRes)
	}

	// 5. Batch preview & batch delete for t2 + t3
	batchPrevBody, _ := json.Marshal(map[string]any{"task_ids": []string{t2.ID, t3.ID}})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks/delete-preview/batch", bytes.NewReader(batchPrevBody))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("batch preview status=%d body=%s", rec.Code, rec.Body.String())
	}

	batchDelBody, _ := json.Marshal(map[string]any{
		"task_ids": []string{t2.ID, t3.ID},
		"options":  map[string]any{"delete_conversations": true, "delete_traces": true},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks/delete/batch", bytes.NewReader(batchDelBody))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("batch delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var batchRes engine.BatchDeleteTaskResult
	if err := json.Unmarshal(rec.Body.Bytes(), &batchRes); err != nil {
		t.Fatalf("decode batch delete: %v", err)
	}
	if batchRes.Succeeded != 2 || batchRes.Failed != 0 {
		t.Fatalf("expected 2 succeeded in batch delete, got %+v", batchRes)
	}

	// 6. GET /api/v1/tasks/delete-audit
	req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks/delete-audit", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete audit status=%d body=%s", rec.Code, rec.Body.String())
	}
	var auditResp struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &auditResp)
	if auditResp.Total < 3 {
		t.Fatalf("expected >= 3 audit records, got %d", auditResp.Total)
	}
}
