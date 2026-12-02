package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/smileboywtu/gatepilot/internal/browser"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

const (
	browserWSWriteTimeout      = 1500 * time.Millisecond
	browserWSPingInterval      = 30 * time.Second
	browserWSPingTimeout       = 10 * time.Second
	browserWSReadLimitByte     = 4096
	browserWSMaxTimeouts       = 2
	browserWSCloseLimitReached = websocket.StatusCode(4429)
)

type browserWSClientCmd struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id,omitempty"`
	Paused    bool   `json:"paused,omitempty"`
}

func (s *Server) handleGetTaskBrowserState(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	bm := s.engine.BrowserManager()
	if bm == nil {
		writeJSON(w, http.StatusOK, browser.LiveStateSnapshot{
			Type:      "state",
			TaskID:    taskID,
			Sessions:  []browser.LiveSessionInfo{},
			Keyframes: []browser.LiveKeyframeSummary{},
		})
		return
	}
	w.Header().Set("X-Accel-Buffering", "no")
	writeJSON(w, http.StatusOK, bm.LiveState(taskID))
}

func (s *Server) handleGetTaskBrowserKeyframe(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	keyframeID := strings.TrimSpace(r.PathValue("keyframeId"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	bm := s.engine.BrowserManager()
	if bm == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "关键帧不存在"})
		return
	}
	jpeg, summary, ok := bm.GetLiveKeyframe(taskID, keyframeID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "关键帧不存在或已被回收"})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(jpeg)))
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Accel-Buffering", "no")
	if summary.URL != "" {
		w.Header().Set("X-GatePilot-Frame-URL", summary.URL)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpeg)
}

func (s *Server) handleTaskBrowserWS(w http.ResponseWriter, r *http.Request) {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.isOriginAllowedForRequest(origin, r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "禁止的 WebSocket 来源 (Origin not allowed)"})
		return
	}
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	bm := s.engine.BrowserManager()
	if bm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "浏览器观测服务未启用"})
		return
	}

	requestedSession := strings.TrimSpace(r.URL.Query().Get("session_id"))
	obs, initState, err := bm.SubscribeLive(taskID, requestedSession)
	if err != nil {
		if errors.Is(err, browser.ErrObserverLimitReached) {
			// Accept WS and close with custom code 4429 so browser WebSocket clients can
			// distinguish limit_reached from generic network errors (HTTP 429 surfaces as 1006).
			w.Header().Set("X-Accel-Buffering", "no")
			if limitConn, aErr := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.wsOriginPatterns(r)}); aErr == nil {
				msg, _ := json.Marshal(map[string]any{
					"type":  "error",
					"code":  "observer_limit_reached",
					"error": "当前浏览器实时观察连接数已达上限，请关闭多余标签页后重试",
				})
				wCtx, wCancel := context.WithTimeout(r.Context(), browserWSWriteTimeout)
				_ = limitConn.Write(wCtx, websocket.MessageText, msg)
				wCancel()
				_ = limitConn.Close(browserWSCloseLimitReached, "observer limit reached")
				return
			}
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error": "当前浏览器实时观察连接数已达上限，请关闭多余标签页后重试",
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer obs.Close()

	// Disable proxy response buffering for reverse proxies (Nginx/Kong/Ingress).
	w.Header().Set("X-Accel-Buffering", "no")

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.wsOriginPatterns(r),
	})
	if err != nil {
		return
	}
	defer func() {
		_ = conn.CloseNow()
	}()
	conn.SetReadLimit(browserWSReadLimitByte)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Read loop: required to service WS control frames (Pong/Close) and read-only viewer commands
	// (select_session, pause). Any remote input or viewport resize commands are intentionally ignored.
	go func() {
		defer cancel()
		for {
			msgType, payload, rErr := conn.Read(ctx)
			if rErr != nil {
				return
			}
			if msgType != websocket.MessageText || len(payload) == 0 {
				continue
			}
			var cmd browserWSClientCmd
			if json.Unmarshal(payload, &cmd) != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(cmd.Type)) {
			case "select_session":
				obs.SelectSession(cmd.SessionID)
			case "pause":
				obs.SetPaused(cmd.Paused)
			default:
				// Read-only observer: ignore any unsupported/input/resize message types.
			}
		}
	}()

	writeTextJSON := func(v any) error {
		raw, mErr := json.Marshal(v)
		if mErr != nil {
			return mErr
		}
		wCtx, wCancel := context.WithTimeout(ctx, browserWSWriteTimeout)
		defer wCancel()
		return conn.Write(wCtx, websocket.MessageText, raw)
	}

	if err := writeTextJSON(initState); err != nil {
		return
	}

	pingTicker := time.NewTicker(browserWSPingInterval)
	defer pingTicker.Stop()

	consecutiveTimeouts := 0
	sendFrame := func(pkt browser.LiveFramePacket) bool {
		bin, eErr := browser.EncodeBinaryFrame(pkt.Meta, pkt.JPEG)
		if eErr != nil {
			return true
		}
		wCtx, wCancel := context.WithTimeout(ctx, browserWSWriteTimeout)
		wErr := conn.Write(wCtx, websocket.MessageBinary, bin)
		wCancel()
		if wErr != nil {
			if errors.Is(wErr, context.DeadlineExceeded) {
				consecutiveTimeouts++
				if consecutiveTimeouts >= browserWSMaxTimeouts {
					return false
				}
				return true
			}
			return false
		}
		consecutiveTimeouts = 0
		return true
	}

	// Flush any initial cached frame delivered upon subscription before entering select loop.
	if pkt, ok := obs.TakeFrame(); ok {
		if !sendFrame(pkt) {
			return
		}
	}

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "observer disconnected")
			return
		case <-obs.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "observer closed")
			return
		case snap := <-obs.StateUpdates():
			if err := writeTextJSON(snap); err != nil {
				return
			}
		case <-obs.FrameNotify():
			if pkt, ok := obs.TakeFrame(); ok {
				if !sendFrame(pkt) {
					_ = conn.Close(websocket.StatusPolicyViolation, "slow observer backpressure timeout")
					return
				}
			}
		case <-pingTicker.C:
			pCtx, pCancel := context.WithTimeout(ctx, browserWSPingTimeout)
			pErr := conn.Ping(pCtx)
			pCancel()
			if pErr != nil {
				_ = conn.Close(websocket.StatusGoingAway, "ping timeout")
				return
			}
		}
	}
}
