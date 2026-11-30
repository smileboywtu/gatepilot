package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestTaskReportMarkdownDownloadAndFormatExt(t *testing.T) {
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 创建任务并写入事实与缺陷，便于校验报告各章节字段
	task, err := mgr.CreateTask(context.Background(), engine.CreateTaskRequest{
		TargetURL:        "https://auth.example.test/register",
		Company:          "示例科技",
		PrimaryObjective: "验证注册入口验证码与频控防线是否存在短板",
		TemplateIDs:      []string{"multi_entry_discovery"},
		Authorized:       true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// 1. 默认 format 缺省应返回 Markdown 并带 Content-Disposition
	today := time.Now().UTC().Format("20060102")
	expectedFilename := "gatepilot-report-" + task.ID + "-" + today + ".md"

	for _, path := range []string{
		"/api/v1/tasks/" + task.ID + "/report",
		"/api/v1/tasks/" + task.ID + "/report?format=md",
		"/api/tasks/" + task.ID + "/report?format=md",
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", path, resp.StatusCode, string(bodyBytes))
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/markdown") || !strings.Contains(strings.ToLower(ct), "utf-8") {
			t.Fatalf("GET %s unexpected Content-Type: %q", path, ct)
		}
		cd := resp.Header.Get("Content-Disposition")
		if !strings.Contains(cd, "attachment") || !strings.Contains(cd, expectedFilename) {
			t.Fatalf("GET %s unexpected Content-Disposition: %q (want %q)", path, cd, expectedFilename)
		}

		body := string(bodyBytes)
		for _, want := range []string{
			"# GatePilot 安全评估报告：",
			"## 一、任务基本信息",
			task.ID,
			"https://auth.example.test/register",
			"## 二、执行摘要与关键结论",
			"## 三、目标与子目标",
			"验证注册入口验证码与频控防线是否存在短板",
			"发现共 **0** 条，其中危急 0 / 高危 0 / 中危 0 / 低危 0",
			"## 四、发现资产列表（Assets）",
			"报告生成时间",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("GET %s markdown missing %q:\n%s", path, want, body)
			}
		}
		for _, forbidden := range []string{
			"关键结论与探索事实（Facts）",
			"发现的安全短板（Findings）",
		} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("GET %s markdown should not contain removed section %q:\n%s", path, forbidden, body)
			}
		}
	}

	// 2. 预留格式 html / pdf 应返回 501 Not Implemented
	for _, fmtName := range []string{"html", "pdf"} {
		resp, err := http.Get(ts.URL + "/api/tasks/" + task.ID + "/report?format=" + fmtName)
		if err != nil {
			t.Fatalf("GET format=%s failed: %v", fmtName, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotImplemented {
			t.Fatalf("GET format=%s expected 501, got %d", fmtName, resp.StatusCode)
		}
	}

	// 3. 任务不存在返回 404
	resp, err := http.Get(ts.URL + "/api/tasks/nonexistent_task_id/report?format=md")
	if err != nil {
		t.Fatalf("GET nonexistent task failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent task, got %d", resp.StatusCode)
	}

	// 4. 未知格式返回 400
	badResp, err := http.Get(ts.URL + "/api/tasks/" + task.ID + "/report?format=xml")
	if err != nil {
		t.Fatalf("GET format=xml failed: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported format, got %d", badResp.StatusCode)
	}
}
