package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/smileboywtu/gatepilot/internal/browser"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

func TestBrowserLiveWSBinaryFrameAndReadOnlySemantics(t *testing.T) {
	mgr := engine.NewManager(engine.ManagerConfig{
		Store: db.NewMemStore(),
		BrowserConfig: browser.Config{
			LiveFPS:                 4,
			LiveMaxObserversPerTask: 2,
			LiveMaxObserversGlobal:  4,
		},
	})
	defer mgr.Close()

	srv := NewWithManager(config.Config{Env: "test"}, db.NewMemStore(), nil, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	task, err := mgr.CreateTask(context.Background(), engine.CreateTaskRequest{
		TargetURL: "https://example.test",
		Note:      "WS Browser Live Test",
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/tasks/" + task.ID + "/browser/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, resp, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.CloseNow()
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("expected X-Accel-Buffering=no, got %q", resp.Header.Get("X-Accel-Buffering"))
	}

	// 1. Initial text message should be state snapshot with configured 4 FPS / 250ms throttle.
	msgType, rawState, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read initial state failed: %v", err)
	}
	if msgType != websocket.MessageText {
		t.Fatalf("expected initial MessageText state, got %v", msgType)
	}
	var initSnap browser.LiveStateSnapshot
	if err := json.Unmarshal(rawState, &initSnap); err != nil {
		t.Fatalf("unmarshal initial state failed: %v", err)
	}
	if initSnap.TaskID != task.ID || initSnap.Config.FPS != 4 || initSnap.Config.ThrottleMs != 250 {
		t.Fatalf("unexpected initial state: %+v", initSnap)
	}

	// 2. Send disallowed input/resize messages: read-only server must ignore without error or disconnect.
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"mouse_click","x":100,"y":200}`))
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","width":800,"height":600}`))

	// 3. Publish synthetic raw JPEG frame and verify WS Binary Frame (JSON + \n\n + JPEG).
	jpegBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x11, 0x22, 0x33, 0xff, 0xd9}
	kfID := mgr.BrowserManager().PublishSyntheticFrame(
		task.ID,
		"sess_live_1",
		"https://example.test/dashboard",
		"Dashboard",
		browser.PresetStealthWinChrome,
		"click #login",
		"probe_done",
		1024,
		640,
		jpegBytes,
		true,
	)
	if kfID == "" {
		t.Fatal("expected non-empty keyframe id")
	}

	var (
		gotBinary bool
		frameMeta browser.LiveFrameMeta
		frameJPEG []byte
	)
	for i := 0; i < 4 && !gotBinary; i++ {
		mt, data, rErr := conn.Read(ctx)
		if rErr != nil {
			t.Fatalf("read ws message failed: %v", rErr)
		}
		if mt == websocket.MessageBinary {
			var dErr error
			frameMeta, frameJPEG, dErr = browser.DecodeBinaryFrame(data)
			if dErr != nil {
				t.Fatalf("DecodeBinaryFrame failed: %v", dErr)
			}
			gotBinary = true
		}
	}
	if !gotBinary {
		t.Fatal("did not receive WS binary frame")
	}
	if frameMeta.SessionID != "sess_live_1" || frameMeta.KeyframeID != kfID || frameMeta.Action != "click #login" {
		t.Fatalf("unexpected binary frame meta: %+v", frameMeta)
	}
	if !bytes.Equal(frameJPEG, jpegBytes) {
		t.Fatalf("binary JPEG bytes mismatch: got %x want %x", frameJPEG, jpegBytes)
	}

	// 4. Verify keyframe REST endpoint returns raw image/jpeg.
	kfResp, err := http.Get(ts.URL + "/api/v1/tasks/" + task.ID + "/browser/keyframes/" + kfID)
	if err != nil {
		t.Fatalf("GET keyframe failed: %v", err)
	}
	defer kfResp.Body.Close()
	if kfResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for keyframe, got %d", kfResp.StatusCode)
	}
	if ct := kfResp.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected Content-Type image/jpeg, got %q", ct)
	}
	body, _ := io.ReadAll(kfResp.Body)
	if !bytes.Equal(body, jpegBytes) {
		t.Fatalf("keyframe HTTP bytes mismatch")
	}

	// 5. Verify per-task observer limit closes WS with custom code 4429 and error JSON so browsers stop retrying.
	conn2, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("second observer dial failed: %v", err)
	}
	defer conn2.CloseNow()

	conn3, _, err3 := websocket.Dial(ctx, wsURL, nil)
	if err3 != nil {
		t.Fatalf("expected third observer to upgrade before custom 4429 close, got dial err: %v", err3)
	}
	defer conn3.CloseNow()

	mt3, errPayload, rErr3 := conn3.Read(ctx)
	if rErr3 != nil || mt3 != websocket.MessageText {
		t.Fatalf("expected JSON error text before 4429 close, got mt=%v err=%v", mt3, rErr3)
	}
	if !strings.Contains(string(errPayload), "observer_limit_reached") {
		t.Fatalf("expected observer_limit_reached error payload, got %s", string(errPayload))
	}
	_, _, closeErr := conn3.Read(ctx)
	if status := websocket.CloseStatus(closeErr); status != websocket.StatusCode(4429) {
		t.Fatalf("expected WS custom close code 4429, got %v (err=%v)", status, closeErr)
	}
}
