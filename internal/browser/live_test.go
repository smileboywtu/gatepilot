package browser

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"sync"
	"testing"
	"time"
)

func TestNormalizeLiveConfigFPS(t *testing.T) {
	def := normalizeLiveConfig(Config{})
	if def.fps != 6 || def.throttleInterval != time.Second/6 {
		t.Fatalf("expected default 6 FPS / 166ms, got fps=%d interval=%v", def.fps, def.throttleInterval)
	}
	if def.maxWidth != 1024 || def.maxHeight != 640 || def.jpegQuality != 55 {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	four := normalizeLiveConfig(Config{LiveFPS: 4})
	if four.fps != 4 || four.throttleInterval != 250*time.Millisecond {
		t.Fatalf("expected 4 FPS / 250ms, got fps=%d interval=%v", four.fps, four.throttleInterval)
	}

	two := normalizeLiveConfig(Config{LiveFPS: 2})
	if two.fps != 2 || two.throttleInterval != 500*time.Millisecond {
		t.Fatalf("expected 2 FPS / 500ms, got fps=%d interval=%v", two.fps, two.throttleInterval)
	}

	capped := normalizeLiveConfig(Config{LiveFPS: 99, LiveJPEGQuality: 5})
	if capped.fps != maxLiveFPS || capped.jpegQuality != 20 {
		t.Fatalf("expected clamped fps=%d quality=20, got fps=%d quality=%d", maxLiveFPS, capped.fps, capped.jpegQuality)
	}
}

func TestScaleJPEGToBounds(t *testing.T) {
	// Synthesize a 1920x1080 JPEG and verify it scales proportionally to 1024x576 within bounds.
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for y := 0; y < 1080; y += 20 {
		for x := 0; x < 1920; x += 20 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("encode synthetic 1080p jpeg failed: %v", err)
	}

	scaled, w, h := scaleJPEGToBounds(raw.Bytes(), 1024, 640, 55)
	if w != 1024 || h != 576 {
		t.Fatalf("expected proportional 1024x576, got %dx%d", w, h)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(scaled))
	if err != nil {
		t.Fatalf("scaled output is not valid JPEG: %v", err)
	}
	if cfg.Width != 1024 || cfg.Height != 576 {
		t.Fatalf("decoded scaled dimensions mismatch: %dx%d", cfg.Width, cfg.Height)
	}

	// Already within bounds should pass through unchanged without re-encoding.
	pass, pw, ph := scaleJPEGToBounds(scaled, 1024, 640, 55)
	if pw != 1024 || ph != 576 || !bytes.Equal(pass, scaled) {
		t.Fatalf("expected in-bounds JPEG passthrough")
	}
}

func TestCatchupNonKeyframeRespectsDedup(t *testing.T) {
	h := newLiveHub(Config{})
	taskID := "task_dedup"
	sessID := "sess_1"

	// Register a synthetic livePageEntry (page=nil so no real CDP call occurs).
	h.mu.Lock()
	h.pages[taskID] = map[string]*livePageEntry{
		sessID: {
			id:      sessID,
			taskID:  taskID,
			info:    LiveSessionInfo{ID: sessID, TaskID: taskID, Active: true, UpdatedAt: time.Now().UTC()},
			deduper: NewFrameDeduper(),
		},
	}
	h.mu.Unlock()

	obs, _, err := h.subscribe(taskID, sessID)
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer obs.Close()

	sameJPEG := []byte{0xff, 0xd8, 0xaa, 0xbb, 0xff, 0xd9}
	// First catch-up delivers frame.
	h.publishManualFrame(taskID, sessID, "https://example.test", "T", "", "goto", "nav_loaded", 1024, 576, sameJPEG, false)
	if _, ok := obs.TakeFrame(); !ok {
		t.Fatal("expected first catch-up frame to be delivered")
	}
	// Identical non-keyframe catch-up must be deduplicated instead of force-sending a duplicate.
	h.publishManualFrame(taskID, sessID, "https://example.test", "T", "", "wait", "action_done", 1024, 576, sameJPEG, false)
	if _, ok := obs.TakeFrame(); ok {
		t.Fatal("expected identical non-keyframe catch-up to be suppressed by deduper")
	}
	// True keyframe persistence (storeKeyframe=true) still persists and delivers with keyframe_id.
	kfID := h.publishManualFrame(taskID, sessID, "https://example.test", "T", "", "probe_done", "probe_done", 1024, 576, sameJPEG, true)
	if kfID == "" {
		t.Fatal("expected keyframe to be persisted")
	}
	pkt, ok := obs.TakeFrame()
	if !ok || pkt.Meta.KeyframeID != kfID {
		t.Fatalf("expected keyframe delivery with id=%s, got ok=%v meta=%+v", kfID, ok, pkt.Meta)
	}
}

func TestBinaryFrameEncodeDecode(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x01, 0x02, 0xff, 0xd9}
	meta := LiveFrameMeta{
		TaskID:    "task_1",
		SessionID: "sess_a",
		Seq:       7,
		URL:       "https://example.test/login",
		Profile:   PresetStealthWinChrome,
		Width:     1024,
		Height:    640,
		Live:      true,
	}

	raw, err := EncodeBinaryFrame(meta, jpeg)
	if err != nil {
		t.Fatalf("EncodeBinaryFrame failed: %v", err)
	}
	if !bytes.Contains(raw, []byte("\n\n")) {
		t.Fatalf("expected \\n\\n separator in binary frame")
	}

	decodedMeta, decodedJPEG, err := DecodeBinaryFrame(raw)
	if err != nil {
		t.Fatalf("DecodeBinaryFrame failed: %v", err)
	}
	if decodedMeta.TaskID != "task_1" || decodedMeta.SessionID != "sess_a" || decodedMeta.Seq != 7 {
		t.Fatalf("decoded metadata mismatch: %+v", decodedMeta)
	}
	if decodedMeta.Format != "jpeg" || decodedMeta.Bytes != len(jpeg) || !decodedMeta.Live {
		t.Fatalf("unexpected metadata fields: %+v", decodedMeta)
	}
	if !bytes.Equal(decodedJPEG, jpeg) {
		t.Fatalf("decoded JPEG mismatch: got %x want %x", decodedJPEG, jpeg)
	}

	if _, _, err := DecodeBinaryFrame([]byte("broken-frame")); !errors.Is(err, ErrInvalidBinaryFrame) {
		t.Fatalf("expected ErrInvalidBinaryFrame, got %v", err)
	}
}

func TestFrameThrottlerLeadingAndTrailing(t *testing.T) {
	var (
		mu      sync.Mutex
		emitted []uint64
	)
	throttler := NewFrameThrottler(60*time.Millisecond, func(pkt LiveFramePacket) {
		mu.Lock()
		emitted = append(emitted, pkt.Meta.Seq)
		mu.Unlock()
	})
	defer throttler.Stop()

	// Burst 4 frames within a single window:
	// seq=1 must fire immediately (Leading), seq=2 and seq=3 must be dropped, seq=4 must fire at window end (Trailing).
	for seq := uint64(1); seq <= 4; seq++ {
		throttler.Push(LiveFramePacket{
			Meta: LiveFrameMeta{Seq: seq},
			JPEG: []byte{byte(seq)},
		})
	}

	mu.Lock()
	if len(emitted) != 1 || emitted[0] != 1 {
		mu.Unlock()
		t.Fatalf("expected immediate leading frame [1], got %v", emitted)
	}
	mu.Unlock()

	time.Sleep(110 * time.Millisecond)

	mu.Lock()
	got := append([]uint64(nil), emitted...)
	mu.Unlock()
	if len(got) != 2 || got[0] != 1 || got[1] != 4 {
		t.Fatalf("expected leading+trailing [1 4], got %v", got)
	}
	if throttler.Dropped() != 2 {
		t.Fatalf("expected 2 dropped intermediate frames, got %d", throttler.Dropped())
	}

	// After going idle, another frame should fire immediately again (zero idle timers left running).
	time.Sleep(90 * time.Millisecond)
	throttler.Push(LiveFramePacket{
		Meta: LiveFrameMeta{Seq: 5},
		JPEG: []byte{5},
	})
	mu.Lock()
	gotAfterIdle := append([]uint64(nil), emitted...)
	mu.Unlock()
	if len(gotAfterIdle) != 3 || gotAfterIdle[2] != 5 {
		t.Fatalf("expected immediate emit after idle [1 4 5], got %v", gotAfterIdle)
	}
}

func TestFrameDeduperAndReset(t *testing.T) {
	d := NewFrameDeduper()
	frameA := []byte("jpeg-bytes-aaa")
	frameB := []byte("jpeg-bytes-bbb")

	if !d.ShouldSend(frameA) {
		t.Fatal("first frameA should be sent")
	}
	if d.ShouldSend(frameA) {
		t.Fatal("consecutive identical frameA should be deduplicated")
	}
	if !d.ShouldSend(frameB) {
		t.Fatal("different frameB should be sent")
	}
	if d.ShouldSend(frameB) {
		t.Fatal("consecutive identical frameB should be deduplicated")
	}

	// Session switch / reconnect calls ForceNext so identical frame is not suppressed into blank screen.
	d.ForceNext()
	if !d.ShouldSend(frameB) {
		t.Fatal("frameB should be sent after ForceNext")
	}
	if d.ShouldSend(frameB) {
		t.Fatal("frameB should deduplicate again once ForceNext is consumed")
	}

	d.Reset()
	if !d.ShouldSend(frameB) {
		t.Fatal("frameB should be sent after Reset")
	}
}

func TestObserverBackpressureLatestOnly(t *testing.T) {
	obs := NewStandaloneObserver("task_bp", "sess_1")
	defer obs.Close()

	// Deliver 5 frames without reading; mailbox size is 1 so 4 old frames must be dropped non-blockingly.
	for seq := uint64(1); seq <= 5; seq++ {
		obs.DeliverFrame(LiveFramePacket{
			Meta: LiveFrameMeta{Seq: seq, TaskID: "task_bp"},
			JPEG: []byte{byte(seq)},
		})
	}

	if obs.DroppedFrames() != 4 {
		t.Fatalf("expected 4 dropped frames under backpressure, got %d", obs.DroppedFrames())
	}

	pkt, ok := obs.TakeFrame()
	if !ok {
		t.Fatal("expected latest frame to be present")
	}
	if pkt.Meta.Seq != 5 {
		t.Fatalf("expected latest seq=5, got %d", pkt.Meta.Seq)
	}
	if _, ok := obs.TakeFrame(); ok {
		t.Fatal("expected empty mailbox after TakeFrame")
	}
}

func TestLiveHubObserverLimitsAndKeyframeRing(t *testing.T) {
	mgr := NewManager(Config{
		LiveMaxObserversPerTask: 2,
		LiveMaxObserversGlobal:  3,
		LiveKeyframesPerTask:    3,
		LiveKeyframeMaxBytes:    25, // Force global FIFO eviction
	})
	defer mgr.Close()

	o1, _, err := mgr.SubscribeLive("task_a", "")
	if err != nil {
		t.Fatalf("o1 subscribe failed: %v", err)
	}
	o2, _, err := mgr.SubscribeLive("task_a", "")
	if err != nil {
		t.Fatalf("o2 subscribe failed: %v", err)
	}
	if _, _, err := mgr.SubscribeLive("task_a", ""); !errors.Is(err, ErrObserverLimitReached) {
		t.Fatalf("expected per-task ErrObserverLimitReached, got %v", err)
	}

	o3, _, err := mgr.SubscribeLive("task_b", "")
	if err != nil {
		t.Fatalf("o3 subscribe failed: %v", err)
	}
	if _, _, err := mgr.SubscribeLive("task_b", ""); !errors.Is(err, ErrObserverLimitReached) {
		t.Fatalf("expected global ErrObserverLimitReached, got %v", err)
	}

	o1.Close()
	o4, _, err := mgr.SubscribeLive("task_b", "")
	if err != nil {
		t.Fatalf("o4 subscribe after release failed: %v", err)
	}
	o2.Close()
	o3.Close()
	o4.Close()

	// Keyframe ring: 10-byte frames with 25-byte global cap -> at most 2 frames survive globally.
	id1 := mgr.PublishSyntheticFrame("task_a", "s1", "https://a/1", "A1", PresetStealthWinChrome, "goto", "probe_done", 1024, 640, bytes.Repeat([]byte("1"), 10), true)
	id2 := mgr.PublishSyntheticFrame("task_a", "s1", "https://a/2", "A2", PresetStealthWinChrome, "click", "probe_done", 1024, 640, bytes.Repeat([]byte("2"), 10), true)
	id3 := mgr.PublishSyntheticFrame("task_b", "s2", "https://b/1", "B1", PresetStealthWinChrome, "goto", "probe_done", 1024, 640, bytes.Repeat([]byte("3"), 10), true)

	if _, _, ok := mgr.GetLiveKeyframe("task_a", id1); ok {
		t.Fatalf("expected oldest keyframe %s to be evicted by global memory cap", id1)
	}
	if got, _, ok := mgr.GetLiveKeyframe("task_a", id2); !ok || len(got) != 10 {
		t.Fatalf("expected keyframe %s to remain available", id2)
	}
	// Cross-task access must be denied.
	if _, _, ok := mgr.GetLiveKeyframe("task_a", id3); ok {
		t.Fatalf("cross-task keyframe lookup should be rejected")
	}
	if got, _, ok := mgr.GetLiveKeyframe("task_b", id3); !ok || len(got) != 10 {
		t.Fatalf("expected task_b keyframe %s to be available", id3)
	}
}

func TestSessionReaperIdleAndMaxAge(t *testing.T) {
	mgr := NewManager(Config{
		SessionTTL:    10 * time.Minute,
		SessionMaxAge: 20 * time.Minute,
	})
	defer mgr.Close()

	now := time.Now()
	mgr.mu.Lock()
	mgr.sessions["idle_expired"] = &browserSession{
		id:         "idle_expired",
		taskID:     "task_1",
		createdAt:  now.Add(-12 * time.Minute),
		lastUsedAt: now.Add(-11 * time.Minute),
	}
	mgr.sessions["max_age_expired"] = &browserSession{
		id:         "max_age_expired",
		taskID:     "task_1",
		createdAt:  now.Add(-25 * time.Minute),
		lastUsedAt: now.Add(-1 * time.Minute), // recently used, but exceeds hard MaxAge
	}
	mgr.sessions["healthy"] = &browserSession{
		id:         "healthy",
		taskID:     "task_1",
		createdAt:  now.Add(-5 * time.Minute),
		lastUsedAt: now.Add(-1 * time.Minute),
	}
	mgr.reapExpiredSessionsLocked()
	_, hasIdle := mgr.sessions["idle_expired"]
	_, hasMaxAge := mgr.sessions["max_age_expired"]
	_, hasHealthy := mgr.sessions["healthy"]
	mgr.mu.Unlock()

	if hasIdle {
		t.Fatal("idle_expired session should have been reaped")
	}
	if hasMaxAge {
		t.Fatal("max_age_expired session should have been reaped by SessionMaxAge hard cap")
	}
	if !hasHealthy {
		t.Fatal("healthy session should remain active")
	}
}
