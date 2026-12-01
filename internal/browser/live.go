package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const (
	defaultLiveFPS                 = 6
	maxLiveFPS                     = 10
	defaultLiveMaxWidth            = 1024
	defaultLiveMaxHeight           = 640
	defaultLiveJPEGQuality         = 55
	defaultLiveMaxObserversPerTask = 4
	defaultLiveMaxObserversGlobal  = 12
	defaultLiveKeyframesPerTask    = 20
	defaultLiveKeyframeMaxBytes    = 32 * 1024 * 1024 // 32 MiB global memory cap
	defaultSessionMaxAge           = 30 * time.Minute
	minThrottleInterval            = 50 * time.Millisecond
)

var (
	// ErrObserverLimitReached is returned when per-task or global live observer limits are exceeded.
	ErrObserverLimitReached = errors.New("browser live observer limit reached")
	// ErrInvalidBinaryFrame is returned when a WS binary frame lacks the JSON + "\n\n" + JPEG structure.
	ErrInvalidBinaryFrame = errors.New("invalid binary frame format")
)

var binaryFrameSeparator = []byte("\n\n")

// LiveFramePacket holds metadata and raw JPEG bytes for a single live or catch-up frame.
type LiveFramePacket struct {
	Meta LiveFrameMeta
	JPEG []byte
}

// EncodeBinaryFrame packs a frame into the wire format: UTF-8 JSON metadata + "\n\n" + raw JPEG bytes.
func EncodeBinaryFrame(meta LiveFrameMeta, jpeg []byte) ([]byte, error) {
	if len(jpeg) == 0 {
		return nil, errors.New("empty jpeg payload")
	}
	if meta.Type == "" {
		meta.Type = "frame"
	}
	if meta.Format == "" {
		meta.Format = "jpeg"
	}
	meta.Bytes = len(jpeg)
	if meta.Timestamp.IsZero() {
		meta.Timestamp = time.Now().UTC()
	}
	header, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(header)+len(binaryFrameSeparator)+len(jpeg))
	out = append(out, header...)
	out = append(out, binaryFrameSeparator...)
	out = append(out, jpeg...)
	return out, nil
}

// DecodeBinaryFrame splits a wire binary frame into its JSON metadata and raw JPEG bytes.
func DecodeBinaryFrame(raw []byte) (LiveFrameMeta, []byte, error) {
	idx := bytes.Index(raw, binaryFrameSeparator)
	if idx <= 0 {
		return LiveFrameMeta{}, nil, ErrInvalidBinaryFrame
	}
	var meta LiveFrameMeta
	if err := json.Unmarshal(raw[:idx], &meta); err != nil {
		return LiveFrameMeta{}, nil, fmt.Errorf("%w: %v", ErrInvalidBinaryFrame, err)
	}
	jpeg := raw[idx+len(binaryFrameSeparator):]
	if len(jpeg) == 0 {
		return LiveFrameMeta{}, nil, ErrInvalidBinaryFrame
	}
	copied := make([]byte, len(jpeg))
	copy(copied, jpeg)
	return meta, copied, nil
}

// FrameThrottler implements Leading + Trailing throttling for screencast frames.
// The first frame in an idle window is emitted immediately; frames arriving during the
// cooldown overwrite pendingFrame (dropping stale intermediates), and the final pending
// frame is flushed when the window ends. Static pages keep zero active timers.
type FrameThrottler struct {
	mu         sync.Mutex
	interval   time.Duration
	emit       func(LiveFramePacket)
	inWindow   bool
	hasPending bool
	pending    LiveFramePacket
	timer      *time.Timer
	stopped    bool
	dropped    uint64
}

// NewFrameThrottler constructs a Leading+Trailing frame throttler with the given minimum interval.
func NewFrameThrottler(interval time.Duration, emit func(LiveFramePacket)) *FrameThrottler {
	if interval < minThrottleInterval {
		interval = minThrottleInterval
	}
	return &FrameThrottler{
		interval: interval,
		emit:     emit,
	}
}

// Push submits a frame to the throttler.
func (t *FrameThrottler) Push(pkt LiveFramePacket) {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	if !t.inWindow {
		t.inWindow = true
		t.timer = time.AfterFunc(t.interval, t.onWindowEnd)
		emit := t.emit
		t.mu.Unlock()
		if emit != nil {
			emit(pkt)
		}
		return
	}
	if t.hasPending {
		t.dropped++
	}
	t.pending = pkt
	t.hasPending = true
	t.mu.Unlock()
}

func (t *FrameThrottler) onWindowEnd() {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	if !t.hasPending {
		t.inWindow = false
		t.timer = nil
		t.mu.Unlock()
		return
	}
	pkt := t.pending
	t.pending = LiveFramePacket{}
	t.hasPending = false
	t.timer = time.AfterFunc(t.interval, t.onWindowEnd)
	emit := t.emit
	t.mu.Unlock()

	if emit != nil {
		emit(pkt)
	}
}

// Dropped returns the number of intermediate frames dropped inside cooldown windows.
func (t *FrameThrottler) Dropped() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped
}

// Stop cancels any pending timer and prevents further emissions.
func (t *FrameThrottler) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	t.hasPending = false
	t.pending = LiveFramePacket{}
	t.inWindow = false
}

// FrameDeduper suppresses identical consecutive raw JPEG byte payloads using SHA-256.
// ForceNext or Reset must be invoked on session switch, reconnect, or viewport change
// to avoid blank screens from hitting stale dedup state.
type FrameDeduper struct {
	mu        sync.Mutex
	hasLast   bool
	lastHash  [32]byte
	forceNext bool
}

// NewFrameDeduper creates a byte-level JPEG frame deduplicator.
func NewFrameDeduper() *FrameDeduper {
	return &FrameDeduper{}
}

// ShouldSend returns true when jpeg differs from the last emitted frame or ForceNext is set.
func (d *FrameDeduper) ShouldSend(jpeg []byte) bool {
	if len(jpeg) == 0 {
		return false
	}
	sum := sha256.Sum256(jpeg)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.forceNext && d.hasLast && d.lastHash == sum {
		return false
	}
	d.lastHash = sum
	d.hasLast = true
	d.forceNext = false
	return true
}

// ForceNext guarantees the next non-empty frame bypasses deduplication.
func (d *FrameDeduper) ForceNext() {
	d.mu.Lock()
	d.forceNext = true
	d.mu.Unlock()
}

// Reset clears the previous hash and forces the next frame to be emitted.
func (d *FrameDeduper) Reset() {
	d.mu.Lock()
	d.hasLast = false
	d.forceNext = true
	d.mu.Unlock()
}

// Observer represents a single read-only live viewer subscribed to a task's browser view.
// It uses a single-slot latest-only frame mailbox so slow consumers never stall screencast capture.
type Observer struct {
	id     string
	taskID string
	hub    *liveHub

	mu          sync.Mutex
	sessionID   string
	paused      bool
	hasFrame    bool
	latestFrame LiveFramePacket
	dropped     uint64
	closed      bool

	frameNotify chan struct{}
	stateCh     chan LiveStateSnapshot
	done        chan struct{}
}

// NewStandaloneObserver creates an Observer decoupled from a hub (useful for unit tests).
func NewStandaloneObserver(taskID, sessionID string) *Observer {
	return &Observer{
		id:          newBrowserID("obs"),
		taskID:      taskID,
		sessionID:   sessionID,
		frameNotify: make(chan struct{}, 1),
		stateCh:     make(chan LiveStateSnapshot, 4),
		done:        make(chan struct{}),
	}
}

// ID returns the observer identifier.
func (o *Observer) ID() string { return o.id }

// FrameNotify fires whenever a new latest frame is available via TakeFrame.
func (o *Observer) FrameNotify() <-chan struct{} { return o.frameNotify }

// StateUpdates emits task browser state snapshots when sessions/keyframes/selection change.
func (o *Observer) StateUpdates() <-chan LiveStateSnapshot { return o.stateCh }

// Done is closed when the observer is unsubscribed or closed.
func (o *Observer) Done() <-chan struct{} { return o.done }

// DeliverFrame overwrites the single latest-frame slot without blocking the caller.
func (o *Observer) DeliverFrame(pkt LiveFramePacket) {
	o.mu.Lock()
	if o.closed || o.paused {
		o.mu.Unlock()
		return
	}
	if o.hasFrame {
		o.dropped++
	}
	o.latestFrame = pkt
	o.hasFrame = true
	o.mu.Unlock()

	select {
	case o.frameNotify <- struct{}{}:
	default:
	}
}

// TakeFrame atomically retrieves and clears the latest pending frame.
func (o *Observer) TakeFrame() (LiveFramePacket, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.hasFrame {
		return LiveFramePacket{}, false
	}
	pkt := o.latestFrame
	o.latestFrame = LiveFramePacket{}
	o.hasFrame = false
	return pkt, true
}

// DroppedFrames returns the number of unread frames overwritten due to consumer backpressure.
func (o *Observer) DroppedFrames() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dropped
}

// SelectedSession returns the currently observed session ID (empty means auto-follow latest active).
func (o *Observer) SelectedSession() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sessionID
}

// Paused reports whether frame delivery is paused for this observer.
func (o *Observer) Paused() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.paused
}

// SelectSession switches the watched session (read-only), resets dedup state, and pushes latest frame.
func (o *Observer) SelectSession(sessionID string) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.sessionID = strings.TrimSpace(sessionID)
	o.mu.Unlock()
	if o.hub != nil {
		o.hub.onObserverChanged(o, true)
	}
}

// SetPaused pauses or resumes live frame delivery for this observer.
func (o *Observer) SetPaused(paused bool) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.paused = paused
	if paused {
		o.hasFrame = false
		o.latestFrame = LiveFramePacket{}
	}
	o.mu.Unlock()
	if o.hub != nil {
		o.hub.onObserverChanged(o, !paused)
	}
}

// Close unsubscribes the observer from the hub and stops unused screencasts immediately.
func (o *Observer) Close() {
	if o.hub != nil {
		o.hub.unsubscribe(o)
		return
	}
	o.markClosed()
}

func (o *Observer) markClosed() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	o.hasFrame = false
	o.latestFrame = LiveFramePacket{}
	close(o.done)
	o.mu.Unlock()
}

func (o *Observer) deliverState(snap LiveStateSnapshot) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	snap.SelectedSessionID = o.sessionID
	snap.Paused = o.paused
	snap.DroppedFrames = o.dropped
	o.mu.Unlock()

	select {
	case o.stateCh <- snap:
	default:
		// Drop oldest unread state snapshot so latest session list always wins.
		select {
		case <-o.stateCh:
		default:
		}
		select {
		case o.stateCh <- snap:
		default:
		}
	}
}

type storedKeyframe struct {
	summary LiveKeyframeSummary
	jpeg    []byte
}

type livePageEntry struct {
	id         string
	taskID     string
	page       *rod.Page
	info       LiveSessionInfo
	deduper    *FrameDeduper
	throttler  *FrameThrottler
	lastFrame  *LiveFramePacket
	casting    bool
	castCancel context.CancelFunc
}

type liveConfig struct {
	fps                 int
	throttleInterval    time.Duration
	maxWidth            int
	maxHeight           int
	jpegQuality         int
	maxObserversPerTask int
	maxObserversGlobal  int
	keyframesPerTask    int
	keyframeMaxBytes    int
}

func normalizeLiveConfig(cfg Config) liveConfig {
	fps := cfg.LiveFPS
	if fps <= 0 {
		fps = defaultLiveFPS
	}
	if fps > maxLiveFPS {
		fps = maxLiveFPS
	}
	interval := time.Second / time.Duration(fps)
	if interval < minThrottleInterval {
		interval = minThrottleInterval
	}
	maxW := cfg.LiveMaxWidth
	if maxW <= 0 {
		maxW = defaultLiveMaxWidth
	}
	if maxW > 1920 {
		maxW = 1920
	}
	maxH := cfg.LiveMaxHeight
	if maxH <= 0 {
		maxH = defaultLiveMaxHeight
	}
	if maxH > 1200 {
		maxH = 1200
	}
	q := cfg.LiveJPEGQuality
	if q <= 0 {
		q = defaultLiveJPEGQuality
	}
	if q < 20 {
		q = 20
	}
	if q > 90 {
		q = 90
	}
	maxPerTask := cfg.LiveMaxObserversPerTask
	if maxPerTask <= 0 {
		maxPerTask = defaultLiveMaxObserversPerTask
	}
	maxGlobal := cfg.LiveMaxObserversGlobal
	if maxGlobal <= 0 {
		maxGlobal = defaultLiveMaxObserversGlobal
	}
	kfPerTask := cfg.LiveKeyframesPerTask
	if kfPerTask <= 0 {
		kfPerTask = defaultLiveKeyframesPerTask
	}
	kfMaxBytes := cfg.LiveKeyframeMaxBytes
	if kfMaxBytes <= 0 {
		kfMaxBytes = defaultLiveKeyframeMaxBytes
	}
	return liveConfig{
		fps:                 fps,
		throttleInterval:    interval,
		maxWidth:            maxW,
		maxHeight:           maxH,
		jpegQuality:         q,
		maxObserversPerTask: maxPerTask,
		maxObserversGlobal:  maxGlobal,
		keyframesPerTask:    kfPerTask,
		keyframeMaxBytes:    kfMaxBytes,
	}
}

type liveHub struct {
	cfg liveConfig
	seq atomic.Uint64

	mu                 sync.Mutex
	pages              map[string]map[string]*livePageEntry // taskID -> sessionID -> entry
	observers          map[string]map[string]*Observer      // taskID -> observerID -> obs
	lastErrByTask      map[string]string
	globalObservers    int
	keyframesByTask    map[string][]*storedKeyframe
	keyframeByID       map[string]*storedKeyframe
	globalKeyframeFIFO []*storedKeyframe
	totalKeyframeBytes int
}

func newLiveHub(cfg Config) *liveHub {
	return &liveHub{
		cfg:             normalizeLiveConfig(cfg),
		pages:           make(map[string]map[string]*livePageEntry),
		observers:       make(map[string]map[string]*Observer),
		lastErrByTask:   make(map[string]string),
		keyframesByTask: make(map[string][]*storedKeyframe),
		keyframeByID:    make(map[string]*storedKeyframe),
	}
}

func (h *liveHub) configSummary() LiveConfigSummary {
	return LiveConfigSummary{
		FPS:                 h.cfg.fps,
		ThrottleMs:          int(h.cfg.throttleInterval / time.Millisecond),
		MaxWidth:            h.cfg.maxWidth,
		MaxHeight:           h.cfg.maxHeight,
		JPEGQuality:         h.cfg.jpegQuality,
		MaxObserversPerTask: h.cfg.maxObserversPerTask,
		MaxObserversGlobal:  h.cfg.maxObserversGlobal,
	}
}

func (h *liveHub) registerPage(taskID, sessionID string, page *rod.Page, info LiveSessionInfo) {
	taskID = strings.TrimSpace(taskID)
	sessionID = strings.TrimSpace(sessionID)
	if taskID == "" || sessionID == "" || page == nil {
		return
	}
	now := time.Now().UTC()
	info.ID = sessionID
	info.TaskID = taskID
	info.Active = true
	if info.StartedAt.IsZero() {
		info.StartedAt = now
	}
	info.UpdatedAt = now

	h.mu.Lock()
	taskPages, ok := h.pages[taskID]
	if !ok {
		taskPages = make(map[string]*livePageEntry)
		h.pages[taskID] = taskPages
	}
	if existing, exists := taskPages[sessionID]; exists {
		if existing.page != page {
			h.stopScreencastLocked(existing)
			existing.page = page
			existing.deduper.Reset()
		}
		existing.info.URL = info.URL
		existing.info.Title = info.Title
		existing.info.Profile = info.Profile
		existing.info.Action = info.Action
		existing.info.ViewportWidth = info.ViewportWidth
		existing.info.ViewportHeight = info.ViewportHeight
		existing.info.Active = true
		existing.info.UpdatedAt = now
	} else {
		taskPages[sessionID] = &livePageEntry{
			id:      sessionID,
			taskID:  taskID,
			page:    page,
			info:    info,
			deduper: NewFrameDeduper(),
		}
	}
	h.reconcileScreencastsLocked(taskID)
	snap := h.snapshotStateLocked(taskID)
	obsList := h.taskObserversLocked(taskID)
	h.mu.Unlock()

	for _, o := range obsList {
		o.deliverState(snap)
	}
}

func (h *liveHub) updatePage(taskID, sessionID, pageURL, title, action string) {
	taskID = strings.TrimSpace(taskID)
	sessionID = strings.TrimSpace(sessionID)
	if taskID == "" || sessionID == "" {
		return
	}
	h.mu.Lock()
	entry := h.getPageLocked(taskID, sessionID)
	if entry == nil {
		h.mu.Unlock()
		return
	}
	if pageURL != "" {
		entry.info.URL = pageURL
	}
	if title != "" {
		entry.info.Title = title
	}
	if action != "" {
		entry.info.Action = action
	}
	entry.info.UpdatedAt = time.Now().UTC()
	snap := h.snapshotStateLocked(taskID)
	obsList := h.taskObserversLocked(taskID)
	h.mu.Unlock()

	for _, o := range obsList {
		o.deliverState(snap)
	}
}

func (h *liveHub) unregisterPage(taskID, sessionID string) {
	taskID = strings.TrimSpace(taskID)
	sessionID = strings.TrimSpace(sessionID)
	if taskID == "" || sessionID == "" {
		return
	}
	h.mu.Lock()
	taskPages := h.pages[taskID]
	entry := taskPages[sessionID]
	if entry == nil {
		h.mu.Unlock()
		return
	}
	h.stopScreencastLocked(entry)
	delete(taskPages, sessionID)
	if len(taskPages) == 0 {
		delete(h.pages, taskID)
	}
	h.reconcileScreencastsLocked(taskID)
	snap := h.snapshotStateLocked(taskID)
	obsList := h.taskObserversLocked(taskID)
	h.mu.Unlock()

	for _, o := range obsList {
		o.deliverState(snap)
	}
}

func (h *liveHub) hasObservers(taskID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.observers[strings.TrimSpace(taskID)]) > 0
}

// publishManualFrame injects a catch-up/keyframe JPEG (A1) into both the keyframe ring and active observers.
func (h *liveHub) publishManualFrame(taskID, sessionID, pageURL, title, profile, action, reason string, width, height int, jpeg []byte, storeKeyframe bool) string {
	taskID = strings.TrimSpace(taskID)
	sessionID = strings.TrimSpace(sessionID)
	if taskID == "" || len(jpeg) == 0 {
		return ""
	}
	copied := make([]byte, len(jpeg))
	copy(copied, jpeg)
	now := time.Now().UTC()

	var kfID string
	h.mu.Lock()
	entry := h.getPageLocked(taskID, sessionID)
	if entry != nil {
		if pageURL == "" {
			pageURL = entry.info.URL
		}
		if title == "" {
			title = entry.info.Title
		}
		if profile == "" {
			profile = entry.info.Profile
		}
		if action == "" {
			action = entry.info.Action
		}
		if width <= 0 {
			width = entry.info.ViewportWidth
		}
		if height <= 0 {
			height = entry.info.ViewportHeight
		}
	}

	if storeKeyframe {
		kfID = h.addKeyframeLocked(LiveKeyframeSummary{
			ID:         newBrowserID("kf"),
			TaskID:     taskID,
			SessionID:  sessionID,
			URL:        pageURL,
			Title:      title,
			Profile:    profile,
			Action:     action,
			Reason:     reason,
			Width:      width,
			Height:     height,
			Bytes:      len(copied),
			CapturedAt: now,
		}, copied)
	}

	pkt := LiveFramePacket{
		Meta: LiveFrameMeta{
			Type:       "frame",
			TaskID:     taskID,
			SessionID:  sessionID,
			Seq:        h.seq.Add(1),
			Timestamp:  now,
			URL:        pageURL,
			Title:      title,
			Profile:    profile,
			Action:     action,
			Width:      width,
			Height:     height,
			Format:     "jpeg",
			Bytes:      len(copied),
			Live:       entry != nil,
			KeyframeID: kfID,
		},
		JPEG: copied,
	}

	var targets []*Observer
	deliverFrame := true
	if entry != nil {
		// Respect byte-level deduplication for non-keyframe catch-ups so unchanged frames are not re-sent.
		// True keyframe persistence updates dedup state and delivers the tagged keyframe when needed.
		changed := entry.deduper.ShouldSend(copied)
		if !changed && !storeKeyframe {
			deliverFrame = false
		} else {
			pktCopy := pkt
			entry.lastFrame = &pktCopy
			targets = h.matchingObserversLocked(taskID, sessionID)
		}
	} else {
		targets = h.taskObserversLocked(taskID)
	}
	snap := h.snapshotStateLocked(taskID)
	allObs := h.taskObserversLocked(taskID)
	h.mu.Unlock()

	if deliverFrame {
		for _, o := range targets {
			o.DeliverFrame(pkt)
		}
	}
	if storeKeyframe {
		for _, o := range allObs {
			o.deliverState(snap)
		}
	}
	return kfID
}

func (h *liveHub) addKeyframeLocked(summary LiveKeyframeSummary, jpeg []byte) string {
	kf := &storedKeyframe{summary: summary, jpeg: jpeg}
	list := append(h.keyframesByTask[summary.TaskID], kf)
	for len(list) > h.cfg.keyframesPerTask {
		evicted := list[0]
		list = list[1:]
		h.removeKeyframeFromGlobalLocked(evicted.summary.ID)
	}
	h.keyframesByTask[summary.TaskID] = list
	h.keyframeByID[summary.ID] = kf
	h.globalKeyframeFIFO = append(h.globalKeyframeFIFO, kf)
	h.totalKeyframeBytes += len(jpeg)

	// Enforce global memory cap via FIFO eviction across tasks.
	for h.totalKeyframeBytes > h.cfg.keyframeMaxBytes && len(h.globalKeyframeFIFO) > 1 {
		oldest := h.globalKeyframeFIFO[0]
		h.globalKeyframeFIFO = h.globalKeyframeFIFO[1:]
		if _, exists := h.keyframeByID[oldest.summary.ID]; !exists {
			continue
		}
		delete(h.keyframeByID, oldest.summary.ID)
		h.totalKeyframeBytes -= len(oldest.jpeg)
		taskList := h.keyframesByTask[oldest.summary.TaskID]
		for i, item := range taskList {
			if item.summary.ID == oldest.summary.ID {
				taskList = append(taskList[:i], taskList[i+1:]...)
				break
			}
		}
		if len(taskList) == 0 {
			delete(h.keyframesByTask, oldest.summary.TaskID)
		} else {
			h.keyframesByTask[oldest.summary.TaskID] = taskList
		}
	}
	return summary.ID
}

func (h *liveHub) removeKeyframeFromGlobalLocked(id string) {
	if kf, ok := h.keyframeByID[id]; ok {
		delete(h.keyframeByID, id)
		h.totalKeyframeBytes -= len(kf.jpeg)
		if h.totalKeyframeBytes < 0 {
			h.totalKeyframeBytes = 0
		}
	}
}

func (h *liveHub) subscribe(taskID, sessionID string) (*Observer, LiveStateSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	sessionID = strings.TrimSpace(sessionID)
	if taskID == "" {
		return nil, LiveStateSnapshot{}, errors.New("task_id is required")
	}

	h.mu.Lock()
	if h.globalObservers >= h.cfg.maxObserversGlobal || len(h.observers[taskID]) >= h.cfg.maxObserversPerTask {
		h.mu.Unlock()
		return nil, LiveStateSnapshot{}, ErrObserverLimitReached
	}

	obs := &Observer{
		id:          newBrowserID("obs"),
		taskID:      taskID,
		sessionID:   sessionID,
		hub:         h,
		frameNotify: make(chan struct{}, 1),
		stateCh:     make(chan LiveStateSnapshot, 4),
		done:        make(chan struct{}),
	}
	if _, ok := h.observers[taskID]; !ok {
		h.observers[taskID] = make(map[string]*Observer)
	}
	h.observers[taskID][obs.id] = obs
	h.globalObservers++

	targetEntry := h.resolveTargetPageLocked(taskID, sessionID)
	var initialFrame *LiveFramePacket
	var catchupPage *rod.Page
	var catchupInfo LiveSessionInfo
	if targetEntry != nil {
		// Force dedup reset on reconnect/new viewer to prevent blank screen.
		targetEntry.deduper.ForceNext()
		if targetEntry.lastFrame != nil {
			cp := *targetEntry.lastFrame
			initialFrame = &cp
		} else if targetEntry.page != nil {
			catchupPage = targetEntry.page
			catchupInfo = targetEntry.info
		}
	} else if list := h.keyframesByTask[taskID]; len(list) > 0 {
		// Fall back to most recent stored keyframe when no live page is currently open.
		lastKF := list[len(list)-1]
		initialFrame = &LiveFramePacket{
			Meta: LiveFrameMeta{
				Type:       "frame",
				TaskID:     lastKF.summary.TaskID,
				SessionID:  lastKF.summary.SessionID,
				Seq:        h.seq.Add(1),
				Timestamp:  lastKF.summary.CapturedAt,
				URL:        lastKF.summary.URL,
				Title:      lastKF.summary.Title,
				Profile:    lastKF.summary.Profile,
				Action:     lastKF.summary.Action,
				Width:      lastKF.summary.Width,
				Height:     lastKF.summary.Height,
				Format:     "jpeg",
				Bytes:      len(lastKF.jpeg),
				Live:       false,
				KeyframeID: lastKF.summary.ID,
			},
			JPEG: lastKF.jpeg,
		}
	}

	h.reconcileScreencastsLocked(taskID)
	snap := h.snapshotStateLocked(taskID)
	snap.SelectedSessionID = obs.sessionID
	otherObs := h.taskObserversLocked(taskID)
	h.mu.Unlock()

	if initialFrame != nil {
		obs.DeliverFrame(*initialFrame)
	} else if catchupPage != nil {
		go h.captureAndPublishCatchup(catchupPage, catchupInfo, "viewer_join", false)
	}
	for _, o := range otherObs {
		if o.id != obs.id {
			o.deliverState(snap)
		}
	}
	return obs, snap, nil
}

func (h *liveHub) unsubscribe(obs *Observer) {
	if obs == nil {
		return
	}
	obs.markClosed()

	h.mu.Lock()
	taskObs := h.observers[obs.taskID]
	if _, exists := taskObs[obs.id]; exists {
		delete(taskObs, obs.id)
		h.globalObservers--
		if h.globalObservers < 0 {
			h.globalObservers = 0
		}
		if len(taskObs) == 0 {
			delete(h.observers, obs.taskID)
		}
	}
	h.reconcileScreencastsLocked(obs.taskID)
	snap := h.snapshotStateLocked(obs.taskID)
	remaining := h.taskObserversLocked(obs.taskID)
	h.mu.Unlock()

	for _, o := range remaining {
		o.deliverState(snap)
	}
}

func (h *liveHub) onObserverChanged(obs *Observer, sendLatest bool) {
	if obs == nil {
		return
	}
	sel := obs.SelectedSession()
	h.mu.Lock()
	targetEntry := h.resolveTargetPageLocked(obs.taskID, sel)
	var latest *LiveFramePacket
	var catchupPage *rod.Page
	var catchupInfo LiveSessionInfo
	if targetEntry != nil && sendLatest {
		// Crucial: clear dedup state on session switch / resume to prevent blank screen.
		targetEntry.deduper.ForceNext()
		if targetEntry.lastFrame != nil {
			cp := *targetEntry.lastFrame
			latest = &cp
		} else if targetEntry.page != nil {
			catchupPage = targetEntry.page
			catchupInfo = targetEntry.info
		}
	}
	h.reconcileScreencastsLocked(obs.taskID)
	snap := h.snapshotStateLocked(obs.taskID)
	h.mu.Unlock()

	obs.deliverState(snap)
	if latest != nil {
		obs.DeliverFrame(*latest)
	} else if catchupPage != nil {
		go h.captureAndPublishCatchup(catchupPage, catchupInfo, "session_switch", false)
	}
}

func (h *liveHub) stateSnapshot(taskID string) LiveStateSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotStateLocked(strings.TrimSpace(taskID))
}

func (h *liveHub) getKeyframe(taskID, keyframeID string) ([]byte, LiveKeyframeSummary, bool) {
	taskID = strings.TrimSpace(taskID)
	keyframeID = strings.TrimSpace(keyframeID)
	h.mu.Lock()
	defer h.mu.Unlock()
	kf, ok := h.keyframeByID[keyframeID]
	if !ok || kf.summary.TaskID != taskID {
		return nil, LiveKeyframeSummary{}, false
	}
	out := make([]byte, len(kf.jpeg))
	copy(out, kf.jpeg)
	return out, kf.summary, true
}

func (h *liveHub) closeAll() {
	h.mu.Lock()
	var toClose []*Observer
	for taskID, taskPages := range h.pages {
		for _, entry := range taskPages {
			h.stopScreencastLocked(entry)
		}
		delete(h.pages, taskID)
	}
	for taskID, obsMap := range h.observers {
		for _, o := range obsMap {
			toClose = append(toClose, o)
		}
		delete(h.observers, taskID)
	}
	h.globalObservers = 0
	h.mu.Unlock()

	for _, o := range toClose {
		o.markClosed()
	}
}

// closeTask stops screencasts, closes all live WS observers, and purges cached keyframes for taskID.
func (h *liveHub) closeTask(taskID string) (observersClosed int, keyframesCleared int) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, 0
	}
	h.mu.Lock()
	if taskPages, ok := h.pages[taskID]; ok {
		for _, entry := range taskPages {
			h.stopScreencastLocked(entry)
		}
		delete(h.pages, taskID)
	}

	var toClose []*Observer
	if obsMap, ok := h.observers[taskID]; ok {
		for _, o := range obsMap {
			toClose = append(toClose, o)
		}
		h.globalObservers -= len(toClose)
		if h.globalObservers < 0 {
			h.globalObservers = 0
		}
		delete(h.observers, taskID)
	}

	if kfs, ok := h.keyframesByTask[taskID]; ok {
		removedIDs := make(map[string]struct{}, len(kfs))
		for _, kf := range kfs {
			removedIDs[kf.summary.ID] = struct{}{}
			delete(h.keyframeByID, kf.summary.ID)
			h.totalKeyframeBytes -= len(kf.jpeg)
		}
		if h.totalKeyframeBytes < 0 {
			h.totalKeyframeBytes = 0
		}
		keyframesCleared = len(kfs)
		delete(h.keyframesByTask, taskID)
		if len(removedIDs) > 0 && len(h.globalKeyframeFIFO) > 0 {
			filtered := h.globalKeyframeFIFO[:0]
			for _, item := range h.globalKeyframeFIFO {
				if item == nil {
					continue
				}
				if _, rm := removedIDs[item.summary.ID]; !rm {
					filtered = append(filtered, item)
				}
			}
			h.globalKeyframeFIFO = filtered
		}
	}
	delete(h.lastErrByTask, taskID)
	h.mu.Unlock()

	for _, o := range toClose {
		o.markClosed()
	}
	return len(toClose), keyframesCleared
}

func (h *liveHub) taskCounts(taskID string) (observers int, keyframes int) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.observers[taskID]), len(h.keyframesByTask[taskID])
}

func (h *liveHub) getPageLocked(taskID, sessionID string) *livePageEntry {
	if m := h.pages[taskID]; m != nil {
		return m[sessionID]
	}
	return nil
}

func (h *liveHub) resolveTargetPageLocked(taskID, sessionID string) *livePageEntry {
	taskPages := h.pages[taskID]
	if len(taskPages) == 0 {
		return nil
	}
	if sessionID != "" {
		if e, ok := taskPages[sessionID]; ok {
			return e
		}
	}
	// Auto-follow the most recently updated active session.
	var newest *livePageEntry
	for _, e := range taskPages {
		if newest == nil || e.info.UpdatedAt.After(newest.info.UpdatedAt) {
			newest = e
		}
	}
	return newest
}

func (h *liveHub) matchingObserversLocked(taskID, sessionID string) []*Observer {
	obsMap := h.observers[taskID]
	if len(obsMap) == 0 {
		return nil
	}
	defaultEntry := h.resolveTargetPageLocked(taskID, "")
	defaultID := ""
	if defaultEntry != nil {
		defaultID = defaultEntry.id
	}
	out := make([]*Observer, 0, len(obsMap))
	for _, o := range obsMap {
		if o.Paused() {
			continue
		}
		sel := o.SelectedSession()
		if sel == sessionID || (sel == "" && sessionID == defaultID) {
			out = append(out, o)
		} else if sel != "" && h.getPageLocked(taskID, sel) == nil && sessionID == defaultID {
			// If an observer pinned a closed session, fall back to the active default session.
			out = append(out, o)
		}
	}
	return out
}

func (h *liveHub) taskObserversLocked(taskID string) []*Observer {
	obsMap := h.observers[taskID]
	if len(obsMap) == 0 {
		return nil
	}
	out := make([]*Observer, 0, len(obsMap))
	for _, o := range obsMap {
		out = append(out, o)
	}
	return out
}

func (h *liveHub) snapshotStateLocked(taskID string) LiveStateSnapshot {
	sessions := make([]LiveSessionInfo, 0, len(h.pages[taskID]))
	for _, e := range h.pages[taskID] {
		sessions = append(sessions, e.info)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	kfList := h.keyframesByTask[taskID]
	keyframes := make([]LiveKeyframeSummary, 0, len(kfList))
	for _, kf := range kfList {
		keyframes = append(keyframes, kf.summary)
	}
	return LiveStateSnapshot{
		Type:      "state",
		TaskID:    taskID,
		Config:    h.configSummary(),
		Sessions:  sessions,
		Keyframes: keyframes,
		Observers: len(h.observers[taskID]),
		LastError: h.lastErrByTask[taskID],
	}
}

func (h *liveHub) reconcileScreencastsLocked(taskID string) {
	taskPages := h.pages[taskID]
	if len(taskPages) == 0 {
		return
	}
	for sessionID, entry := range taskPages {
		watchers := h.matchingObserversLocked(taskID, sessionID)
		needStream := len(watchers) > 0 && entry.page != nil
		if needStream && !entry.casting {
			h.startScreencastLocked(entry)
		} else if !needStream && entry.casting {
			h.stopScreencastLocked(entry)
		}
	}
}

func (h *liveHub) startScreencastLocked(entry *livePageEntry) {
	if entry == nil || entry.page == nil || entry.casting {
		return
	}
	castCtx, cancel := context.WithCancel(context.Background())
	entry.casting = true
	entry.info.Streaming = true
	entry.castCancel = cancel
	entry.deduper.ForceNext()

	taskID := entry.taskID
	sessionID := entry.id
	entry.throttler = NewFrameThrottler(h.cfg.throttleInterval, func(pkt LiveFramePacket) {
		h.mu.Lock()
		cur := h.getPageLocked(taskID, sessionID)
		if cur == nil || !cur.deduper.ShouldSend(pkt.JPEG) {
			h.mu.Unlock()
			return
		}
		delete(h.lastErrByTask, taskID)
		pkt.Meta.Seq = h.seq.Add(1)
		pkt.Meta.URL = cur.info.URL
		pkt.Meta.Title = cur.info.Title
		pkt.Meta.Profile = cur.info.Profile
		pkt.Meta.Action = cur.info.Action
		pkt.Meta.Live = true
		cp := pkt
		cur.lastFrame = &cp
		targets := h.matchingObserversLocked(taskID, sessionID)
		h.mu.Unlock()

		for _, o := range targets {
			o.DeliverFrame(pkt)
		}
	})

	page := entry.page
	throttler := entry.throttler
	q := h.cfg.jpegQuality
	maxW := h.cfg.maxWidth
	maxH := h.cfg.maxHeight
	everyNth := 1

	go func() {
		castPage := page.Context(castCtx)
		stopEvents := castPage.EachEvent(func(e *proto.PageScreencastFrame) {
			if e == nil {
				return
			}
			// Always Ack promptly in a separate goroutine so Chromium continues pushing frames.
			sid := e.SessionID
			go func() {
				ackCtx, ackCancel := context.WithTimeout(context.Background(), time.Second)
				defer ackCancel()
				_ = (proto.PageScreencastFrameAck{SessionID: sid}).Call(page.Context(ackCtx))
			}()
			if len(e.Data) == 0 {
				return
			}
			jpegData := make([]byte, len(e.Data))
			copy(jpegData, e.Data)
			w, hgt := maxW, maxH
			if cfg, cErr := jpeg.DecodeConfig(bytes.NewReader(jpegData)); cErr == nil && cfg.Width > 0 && cfg.Height > 0 {
				w, hgt = cfg.Width, cfg.Height
			} else if e.Metadata != nil {
				if e.Metadata.DeviceWidth > 0 {
					w = int(e.Metadata.DeviceWidth)
				}
				if e.Metadata.DeviceHeight > 0 {
					hgt = int(e.Metadata.DeviceHeight)
				}
			}
			throttler.Push(LiveFramePacket{
				Meta: LiveFrameMeta{
					Type:      "frame",
					TaskID:    taskID,
					SessionID: sessionID,
					Timestamp: time.Now().UTC(),
					Width:     w,
					Height:    hgt,
					Format:    "jpeg",
					Bytes:     len(jpegData),
					Live:      true,
				},
				JPEG: jpegData,
			})
		})
		go stopEvents()

		if sErr := (proto.PageStartScreencast{
			Format:        proto.PageStartScreencastFormatJpeg,
			Quality:       &q,
			MaxWidth:      &maxW,
			MaxHeight:     &maxH,
			EveryNthFrame: &everyNth,
		}).Call(castPage); sErr != nil && castCtx.Err() == nil {
			log.Printf("browser live: Page.startScreencast failed (task=%s session=%s): %v", taskID, sessionID, sErr)
			h.mu.Lock()
			h.lastErrByTask[taskID] = fmt.Sprintf("实时推流启动失败: %v", sErr)
			snap := h.snapshotStateLocked(taskID)
			obsList := h.taskObserversLocked(taskID)
			h.mu.Unlock()
			for _, o := range obsList {
				o.deliverState(snap)
			}
		}

		<-castCtx.Done()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer stopCancel()
		_ = (proto.PageStopScreencast{}).Call(page.Context(stopCtx))
	}()
}

func (h *liveHub) stopScreencastLocked(entry *livePageEntry) {
	if entry == nil {
		return
	}
	if entry.throttler != nil {
		entry.throttler.Stop()
		entry.throttler = nil
	}
	if entry.castCancel != nil {
		entry.castCancel()
		entry.castCancel = nil
	}
	entry.casting = false
	entry.info.Streaming = false
}

// captureAndPublishCatchup captures a bounded single JPEG frame without altering remote viewport
// (preserving L1 stealth metrics), scales it within maxWidth×maxHeight to keep payload sizes
// aligned with live screencast frames, and publishes it to viewers and/or the keyframe ring.
func (h *liveHub) captureAndPublishCatchup(page *rod.Page, info LiveSessionInfo, reason string, storeKeyframe bool) {
	if page == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	q := h.cfg.jpegQuality
	res, err := (proto.PageCaptureScreenshot{
		Format:           proto.PageCaptureScreenshotFormatJpeg,
		Quality:          &q,
		OptimizeForSpeed: true,
	}).Call(page.Context(ctx))
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("browser live: Page.captureScreenshot failed (task=%s session=%s reason=%s): %v",
				info.TaskID, info.ID, reason, err)
		}
		return
	}
	if res == nil || len(res.Data) == 0 {
		return
	}
	scaled, sw, sh := scaleJPEGToBounds(res.Data, h.cfg.maxWidth, h.cfg.maxHeight, h.cfg.jpegQuality)
	if sw <= 0 {
		sw = info.ViewportWidth
	}
	if sh <= 0 {
		sh = info.ViewportHeight
	}
	h.publishManualFrame(
		info.TaskID,
		info.ID,
		info.URL,
		info.Title,
		info.Profile,
		info.Action,
		reason,
		sw,
		sh,
		scaled,
		storeKeyframe,
	)
}

// captureKeyframe stores a keyframe (preferring a valid recent screencast frame already scaled
// within maxWidth×maxHeight, falling back to a scaled CDP screenshot otherwise).
func (h *liveHub) captureKeyframe(page *rod.Page, info LiveSessionInfo, reason string, storeKeyframe bool) {
	if h == nil || strings.TrimSpace(info.TaskID) == "" || strings.TrimSpace(info.ID) == "" {
		return
	}
	// If this is only a catch-up (not persisting a keyframe) and nobody is watching, skip work entirely.
	if !storeKeyframe && !h.hasObservers(info.TaskID) {
		return
	}
	// Prefer reusing the latest valid scaled screencast frame for the same URL (covering static
	// wait windows where CDP emits 0 new frames because the page did not change).
	h.mu.Lock()
	entry := h.getPageLocked(info.TaskID, info.ID)
	var freshJPEG []byte
	var freshW, freshH int
	if entry != nil && entry.lastFrame != nil && len(entry.lastFrame.JPEG) > 0 {
		sameURL := info.URL == "" || entry.lastFrame.Meta.URL == "" || entry.lastFrame.Meta.URL == info.URL
		withinBounds := entry.lastFrame.Meta.Width > 0 && entry.lastFrame.Meta.Height > 0 &&
			entry.lastFrame.Meta.Width <= h.cfg.maxWidth && entry.lastFrame.Meta.Height <= h.cfg.maxHeight
		age := time.Since(entry.lastFrame.Meta.Timestamp)
		if sameURL && withinBounds && age <= 15*time.Second {
			freshJPEG = make([]byte, len(entry.lastFrame.JPEG))
			copy(freshJPEG, entry.lastFrame.JPEG)
			freshW = entry.lastFrame.Meta.Width
			freshH = entry.lastFrame.Meta.Height
		}
	}
	h.mu.Unlock()

	if len(freshJPEG) > 0 {
		h.publishManualFrame(
			info.TaskID,
			info.ID,
			info.URL,
			info.Title,
			info.Profile,
			info.Action,
			reason,
			freshW,
			freshH,
			freshJPEG,
			storeKeyframe,
		)
		return
	}
	h.captureAndPublishCatchup(page, info, reason, storeKeyframe)
}

// scaleJPEGToBounds downscales a JPEG image proportionally into maxW×maxH using bilinear sampling
// so fallback keyframes match live screencast byte budgets (target ~15-40 KB).
func scaleJPEGToBounds(raw []byte, maxW, maxH, quality int) ([]byte, int, int) {
	if len(raw) == 0 || maxW <= 0 || maxH <= 0 {
		return raw, 0, 0
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return raw, 0, 0
	}
	if cfg.Width <= maxW && cfg.Height <= maxH {
		return raw, cfg.Width, cfg.Height
	}
	src, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw, cfg.Width, cfg.Height
	}
	scaleW := float64(maxW) / float64(cfg.Width)
	scaleH := float64(maxH) / float64(cfg.Height)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	dstW := int(float64(cfg.Width)*scale + 0.5)
	dstH := int(float64(cfg.Height)*scale + 0.5)
	if dstW < 1 {
		dstW = 1
	}
	if dstH < 1 {
		dstH = 1
	}
	dst := bilinearScale(src, dstW, dstH)
	if quality < 20 || quality > 90 {
		quality = defaultLiveJPEGQuality
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
		return raw, cfg.Width, cfg.Height
	}
	return out.Bytes(), dstW, dstH
}

func bilinearScale(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y0 >= srcH-1 {
			y0 = srcH - 1
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x0 >= srcW-1 {
				x0 = srcW - 1
				x1 = srcW - 1
			}
			fx := sx - float64(x0)

			r00, g00, b00, _ := src.At(sb.Min.X+x0, sb.Min.Y+y0).RGBA()
			r10, g10, b10, _ := src.At(sb.Min.X+x1, sb.Min.Y+y0).RGBA()
			r01, g01, b01, _ := src.At(sb.Min.X+x0, sb.Min.Y+y1).RGBA()
			r11, g11, b11, _ := src.At(sb.Min.X+x1, sb.Min.Y+y1).RGBA()

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := uint8((w00*float64(r00) + w10*float64(r10) + w01*float64(r01) + w11*float64(r11)) / 257.0)
			g := uint8((w00*float64(g00) + w10*float64(g10) + w01*float64(g01) + w11*float64(g11)) / 257.0)
			b := uint8((w00*float64(b00) + w10*float64(b10) + w01*float64(b01) + w11*float64(b11)) / 257.0)
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return dst
}

// --- Public Manager read-only observer APIs ---

// SubscribeLive attaches a read-only observer for a task's browser pages.
func (m *Manager) SubscribeLive(taskID, sessionID string) (*Observer, LiveStateSnapshot, error) {
	if m == nil || m.live == nil {
		return nil, LiveStateSnapshot{}, errors.New("browser manager not initialized")
	}
	return m.live.subscribe(taskID, sessionID)
}

// LiveState returns the current read-only browser observer state snapshot for a task.
func (m *Manager) LiveState(taskID string) LiveStateSnapshot {
	if m == nil || m.live == nil {
		return LiveStateSnapshot{TaskID: taskID}
	}
	return m.live.stateSnapshot(taskID)
}

// GetLiveKeyframe returns raw JPEG bytes and summary metadata for an in-memory task keyframe.
func (m *Manager) GetLiveKeyframe(taskID, keyframeID string) ([]byte, LiveKeyframeSummary, bool) {
	if m == nil || m.live == nil {
		return nil, LiveKeyframeSummary{}, false
	}
	return m.live.getKeyframe(taskID, keyframeID)
}

// PublishSyntheticFrame pushes a raw JPEG frame directly into the live hub (used by tests).
func (m *Manager) PublishSyntheticFrame(taskID, sessionID, pageURL, title, profile, action, reason string, width, height int, jpeg []byte, storeKeyframe bool) string {
	if m == nil || m.live == nil {
		return ""
	}
	return m.live.publishManualFrame(taskID, sessionID, pageURL, title, profile, action, reason, width, height, jpeg, storeKeyframe)
}
