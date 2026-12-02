package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

type browserSession struct {
	id         string
	taskID     string
	incognito  *rod.Browser
	page       *rod.Page
	createdAt  time.Time
	lastUsedAt time.Time
}

// Manager coordinates a shared Chromium/CDP connection, concurrency limits,
// optional session-scoped Incognito browser contexts, and read-only live observation.
type Manager struct {
	cfg Config
	sem chan struct{}

	mu         sync.Mutex
	browser    *rod.Browser
	launcher   *launcher.Launcher
	sessions   map[string]*browserSession
	lastErrMsg string

	live     *liveHub
	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewManager creates a lazy-initialized browser runtime manager.
func NewManager(cfg Config) *Manager {
	if cfg.MaxPages <= 0 {
		cfg.MaxPages = 3
	}
	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 30 * time.Second
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 5 * time.Minute
	}
	if cfg.SessionMaxAge <= 0 {
		cfg.SessionMaxAge = defaultSessionMaxAge
	}
	m := &Manager{
		cfg:      cfg,
		sem:      make(chan struct{}, cfg.MaxPages),
		sessions: make(map[string]*browserSession),
		live:     newLiveHub(cfg),
		stopCh:   make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

func (m *Manager) reapLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.mu.Lock()
			m.reapExpiredSessionsLocked()
			m.mu.Unlock()
		}
	}
}

// Close releases all active sessions, live observers, and disconnects/terminates the browser.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
	if m.live != nil {
		m.live.closeAll()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.sessions {
		if s.page != nil {
			_ = s.page.Close()
		}
		if s.incognito != nil {
			_ = s.incognito.Close()
		}
		delete(m.sessions, id)
	}
	if m.browser != nil {
		_ = m.browser.Close()
		m.browser = nil
	}
	if m.launcher != nil {
		m.launcher.Cleanup()
		m.launcher = nil
	}
}

// CloseTaskSessions closes all Incognito browser sessions, live WS observers, screencasts,
// and in-memory keyframes belonging to taskID.
func (m *Manager) CloseTaskSessions(taskID string) (sessionsClosed int, observersClosed int, keyframesCleared int) {
	if m == nil {
		return 0, 0, 0
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, 0, 0
	}

	m.mu.Lock()
	var toClose []*browserSession
	for id, s := range m.sessions {
		if s.taskID == taskID {
			toClose = append(toClose, s)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()

	for _, s := range toClose {
		if m.live != nil {
			m.live.unregisterPage(taskID, s.id)
		}
		if s.page != nil {
			_ = s.page.Close()
		}
		if s.incognito != nil {
			_ = s.incognito.Close()
		}
	}
	sessionsClosed = len(toClose)

	if m.live != nil {
		observersClosed, keyframesCleared = m.live.closeTask(taskID)
	}
	return sessionsClosed, observersClosed, keyframesCleared
}

// TaskResourceCounts returns active browser session, WS observer, and cached keyframe counts for taskID.
func (m *Manager) TaskResourceCounts(taskID string) (sessions int, observers int, keyframes int) {
	if m == nil {
		return 0, 0, 0
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, 0, 0
	}
	m.mu.Lock()
	for _, s := range m.sessions {
		if s.taskID == taskID {
			sessions++
		}
	}
	m.mu.Unlock()
	if m.live != nil {
		observers, keyframes = m.live.taskCounts(taskID)
	}
	return sessions, observers, keyframes
}

func (m *Manager) ensureBrowser() (*rod.Browser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.reapExpiredSessionsLocked()

	if m.browser != nil {
		// Quick liveness check via Browser.getVersion.
		if _, err := (proto.BrowserGetVersion{}).Call(m.browser); err == nil {
			return m.browser, nil
		}
		_ = m.browser.Close()
		m.browser = nil
	}

	cdpURL := strings.TrimSpace(m.cfg.CDPURL)
	if cdpURL != "" {
		controlURL, err := resolveControlURL(cdpURL)
		if err != nil {
			m.lastErrMsg = err.Error()
			return nil, err
		}
		b := rod.New().ControlURL(controlURL)
		if err := b.Connect(); err != nil {
			m.lastErrMsg = fmt.Sprintf("connect remote CDP %s failed: %v", cdpURL, err)
			return nil, errors.New(m.lastErrMsg)
		}
		m.browser = b
		m.lastErrMsg = ""
		return b, nil
	}

	binPath := strings.TrimSpace(m.cfg.BinPath)
	if binPath == "" {
		var found bool
		binPath, found = launcher.LookPath()
		if !found {
			m.lastErrMsg = "未检测到可用的 Chromium/Chrome 浏览器且未配置 GATEPILOT_BROWSER_CDP_URL，browser_probe 已优雅降级（L0 http_probe 不受影响）"
			return nil, errors.New(m.lastErrMsg)
		}
	}

	l := launcher.New().
		Bin(binPath).
		Leakless(true).
		Headless(true).
		NoSandbox(true).
		Set("disable-blink-features", "AutomationControlled").
		Set("disable-dev-shm-usage").
		Set("disable-background-timer-throttling").
		Set("disable-backgrounding-occluded-windows").
		Set("disable-renderer-backgrounding")
	u, err := l.Launch()
	if err != nil {
		m.lastErrMsg = fmt.Sprintf("launch local browser (%s) failed: %v", binPath, err)
		return nil, errors.New(m.lastErrMsg)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		l.Cleanup()
		m.lastErrMsg = fmt.Sprintf("connect local browser failed: %v", err)
		return nil, errors.New(m.lastErrMsg)
	}
	m.launcher = l
	m.browser = b
	m.lastErrMsg = ""
	return b, nil
}

var lookupIP = net.LookupIP

func rewriteHostToIP(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("empty CDP endpoint")
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", err
	}
	host := parsed.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil {
		return parsed.String(), nil
	}
	ips, err := lookupIP(host)
	if err != nil || len(ips) == 0 {
		if err != nil {
			return "", fmt.Errorf("lookup %s: %w", host, err)
		}
		return "", fmt.Errorf("lookup %s: no addresses found", host)
	}
	var chosen net.IP
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			chosen = v4
			break
		}
	}
	if chosen == nil {
		chosen = ips[0]
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(chosen.String(), port)
	} else {
		parsed.Host = chosen.String()
	}
	return parsed.String(), nil
}

func resolveControlURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	rewritten, err := rewriteHostToIP(u)
	if err != nil {
		return "", fmt.Errorf("resolve CDP host %s: %w", u, err)
	}
	if strings.HasPrefix(rewritten, "ws://") || strings.HasPrefix(rewritten, "wss://") {
		return rewritten, nil
	}
	// Allow passing http://browser:9222 and auto-discovering the WebSocket debugger URL.
	resolved, err := launcher.ResolveURL(rewritten)
	if err != nil {
		return "", fmt.Errorf("resolve CDP endpoint %s: %w", rewritten, err)
	}
	if finalWS, rErr := rewriteHostToIP(resolved); rErr == nil {
		return finalWS, nil
	}
	return resolved, nil
}

func (m *Manager) reapExpiredSessionsLocked() {
	now := time.Now()
	for id, s := range m.sessions {
		idleExpired := m.cfg.SessionTTL > 0 && now.Sub(s.lastUsedAt) > m.cfg.SessionTTL
		maxAgeExpired := m.cfg.SessionMaxAge > 0 && !s.createdAt.IsZero() && now.Sub(s.createdAt) > m.cfg.SessionMaxAge
		if idleExpired || maxAgeExpired {
			if m.live != nil && s.taskID != "" {
				m.live.unregisterPage(s.taskID, s.id)
			}
			if s.page != nil {
				_ = s.page.Close()
			}
			if s.incognito != nil {
				_ = s.incognito.Close()
			}
			delete(m.sessions, id)
		}
	}
}

// RunProbe executes a guarded, dyed, and recorded L1/L2 browser probe against an authorized URL.
func (m *Manager) RunProbe(
	ctx context.Context,
	req ProbeRequest,
	guard *guardrails.Guard,
	store db.Store,
	meta recorder.Meta,
) (*ProbeResult, error) {
	targetURL := strings.TrimSpace(req.URL)
	if targetURL == "" {
		return nil, errors.New("url is required")
	}
	parsedTarget, err := url.Parse(targetURL)
	if err != nil || parsedTarget.Host == "" {
		return nil, fmt.Errorf("invalid target url: %q", targetURL)
	}
	if scheme := strings.ToLower(parsedTarget.Scheme); scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported target url scheme %q (only http/https allowed)", parsedTarget.Scheme)
	}

	// Pre-flight scope check before even acquiring a browser slot.
	if guard != nil {
		preReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err := guard.CheckScope(preReq); err != nil {
			return nil, err
		}
	}

	b, err := m.ensureBrowser()
	if err != nil {
		return &ProbeResult{
			Available: false,
			Message:   err.Error(),
		}, nil
	}

	// Acquire concurrency slot.
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	timeout := m.cfg.DefaultTimeout
	if req.TimeoutSeconds > 0 {
		sec := req.TimeoutSeconds
		if sec > 120 {
			sec = 120
		}
		timeout = time.Duration(sec) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	profile := ResolveProfile(req.Profile)
	observe := true
	if req.ObserveFingerprints != nil {
		observe = *req.ObserveFingerprints
	}

	var (
		incognito     *rod.Browser
		page          *rod.Page
		reused        bool
		sessID        = strings.TrimSpace(req.SessionID)
		taskID        = strings.TrimSpace(meta.RunID)
		liveSessionID = sessID
	)
	if liveSessionID == "" {
		liveSessionID = newBrowserID("probe")
	}

	if sessID != "" {
		m.mu.Lock()
		m.reapExpiredSessionsLocked()
		if existing, ok := m.sessions[sessID]; ok && existing.page != nil {
			incognito = existing.incognito
			page = existing.page
			existing.lastUsedAt = time.Now()
			if existing.taskID == "" && taskID != "" {
				existing.taskID = taskID
			}
			reused = true
		}
		m.mu.Unlock()
	}

	if !reused {
		incognito, err = b.Incognito()
		if err != nil {
			return nil, fmt.Errorf("create incognito context: %w", err)
		}
		page, err = incognito.Page(proto.TargetCreateTarget{URL: "about:blank"})
		if err != nil {
			_ = incognito.Close()
			return nil, fmt.Errorf("create browser page: %w", err)
		}
		now := time.Now()
		if sessID != "" {
			m.mu.Lock()
			m.sessions[sessID] = &browserSession{
				id:         sessID,
				taskID:     taskID,
				incognito:  incognito,
				page:       page,
				createdAt:  now,
				lastUsedAt: now,
			}
			m.mu.Unlock()
		} else {
			defer func() {
				if m.live != nil && taskID != "" {
					m.live.unregisterPage(taskID, liveSessionID)
				}
				_ = page.Close()
				_ = incognito.Close()
			}()
		}
	}

	if m.live != nil && taskID != "" {
		m.live.registerPage(taskID, liveSessionID, page, LiveSessionInfo{
			ID:             liveSessionID,
			TaskID:         taskID,
			URL:            targetURL,
			Profile:        profile.Name,
			Action:         "init",
			ViewportWidth:  profile.ViewportWidth,
			ViewportHeight: profile.ViewportHeight,
		})
	}

	p := page.Context(runCtx)

	// 1. Apply CDP-level emulation & anti-debug settings.
	if profile.UserAgent != "" {
		acceptLang := profile.Locale
		if profile.HideAutomation {
			acceptLang = formatAcceptLanguage(profile.Locale)
		}
		uaOverride := proto.EmulationSetUserAgentOverride{
			UserAgent:      profile.UserAgent,
			AcceptLanguage: acceptLang,
			Platform:       profile.Platform,
		}
		if profile.UAPlatform != "" {
			arch := "x86"
			model := ""
			platVer := "15.0.0"
			if profile.Mobile {
				arch = "arm"
				model = "Pixel 8"
				platVer = "14.0.0"
			} else if profile.UAPlatform == "macOS" {
				platVer = "14.0.0"
			}
			uaOverride.UserAgentMetadata = &proto.EmulationUserAgentMetadata{
				Brands: []*proto.EmulationUserAgentBrandVersion{
					{Brand: "Not(A:Brand", Version: "99"},
					{Brand: "Google Chrome", Version: "133"},
					{Brand: "Chromium", Version: "133"},
				},
				FullVersionList: []*proto.EmulationUserAgentBrandVersion{
					{Brand: "Not(A:Brand", Version: "99.0.0.0"},
					{Brand: "Google Chrome", Version: "133.0.0.0"},
					{Brand: "Chromium", Version: "133.0.0.0"},
				},
				Platform:        profile.UAPlatform,
				PlatformVersion: platVer,
				Architecture:    arch,
				Model:           model,
				Mobile:          profile.Mobile,
				Bitness:         "64",
				FullVersion:     "133.0.0.0",
			}
		}
		_ = uaOverride.Call(p)
	}
	if profile.CPUCores > 0 {
		_ = proto.EmulationSetHardwareConcurrencyOverride{
			HardwareConcurrency: profile.CPUCores,
		}.Call(p)
	}
	if profile.ViewportWidth > 0 && profile.ViewportHeight > 0 {
		_ = proto.EmulationSetDeviceMetricsOverride{
			Width:             profile.ViewportWidth,
			Height:            profile.ViewportHeight,
			DeviceScaleFactor: profile.DeviceScaleFactor,
			Mobile:            profile.Mobile,
			ScreenWidth:       &profile.ViewportWidth,
			ScreenHeight:      &profile.ViewportHeight,
		}.Call(p)
	}
	if profile.Timezone != "" {
		_ = proto.EmulationSetTimezoneOverride{TimezoneID: profile.Timezone}.Call(p)
	}
	if profile.Locale != "" {
		_ = proto.EmulationSetLocaleOverride{Locale: profile.Locale}.Call(p)
	}

	var dbgMu sync.Mutex
	debuggerPauses := 0
	if profile.AntiDebug {
		_, _ = (proto.DebuggerEnable{}).Call(p)
		_ = proto.DebuggerSetSkipAllPauses{Skip: true}.Call(p)
	}

	// 2. Register L1 InitScripts (observer -> stealth -> user init_script) for new documents.
	if !reused {
		if observe {
			_, _ = p.EvalOnNewDocument(BuildObserverInitScript())
		}
		_, _ = p.EvalOnNewDocument(BuildStealthInitScript(profile))
		if s := strings.TrimSpace(req.InitScript); s != "" {
			_, _ = p.EvalOnNewDocument(s)
		}
	} else if s := strings.TrimSpace(req.InitScript); s != "" {
		_, _ = p.EvalOnNewDocument(s)
	}

	// 3. Apply pre-navigation storage operations (clear_before, inject_cookies, strip_cookies).
	applyPreNavStorageOps(p, targetURL, parsedTarget.Host, req.StorageOps)

	// 4. Attach CDP Fetch + Network bridge for Guardrails, Dyeing, and Traffic Recording.
	var (
		trafficMu    sync.Mutex
		reqStartMap  = make(map[string][]capturedReqMeta)
		capturedList = make([]CapturedTrafficSummary, 0, 16)
	)

	_ = proto.NetworkEnable{}.Call(p)
	stopNet := p.EachEvent(
		func(e *proto.DebuggerPaused) {
			dbgMu.Lock()
			debuggerPauses++
			dbgMu.Unlock()
			_ = proto.DebuggerResume{}.Call(p)
		},
		func(e *proto.NetworkResponseReceived) {
			if e == nil || e.Response == nil {
				return
			}
			rt := e.Type
			if rt != proto.NetworkResourceTypeDocument &&
				rt != proto.NetworkResourceTypeXHR &&
				rt != proto.NetworkResourceTypeFetch {
				return
			}
			trafficMu.Lock()
			queue := reqStartMap[e.Response.URL]
			var rm capturedReqMeta
			tracked := false
			if len(queue) > 0 {
				rm = queue[0]
				reqStartMap[e.Response.URL] = queue[1:]
				tracked = true
			}
			trafficMu.Unlock()
			if !tracked {
				return
			}

			respHeaders := make(http.Header, len(e.Response.Headers))
			for k, v := range e.Response.Headers {
				respHeaders.Add(k, v.Str())
			}

			var respBodyStr string
			if bodyRes, bErr := (proto.NetworkGetResponseBody{RequestID: e.RequestID}).Call(p); bErr == nil && bodyRes != nil {
				respBodyStr = bodyRes.Body
			}

			tid := newBrowserID("tr")
			if store != nil {
				rec := db.TrafficRecord{
					ID:          tid,
					ProjectID:   meta.ProjectID,
					RunID:       meta.RunID,
					StepID:      meta.StepID,
					AssetNodeID: meta.AssetNodeID,
					Method:      rm.method,
					URL:         e.Response.URL,
					ReqHeaders:  recorder.RedactHeaders(rm.headers),
					ReqBody:     recorder.RedactBody([]byte(rm.postData)),
					StatusCode:  e.Response.Status,
					RespHeaders: recorder.RedactHeaders(respHeaders),
					RespBody:    recorder.RedactBody([]byte(respBodyStr)),
					DurationMs:  time.Since(rm.startedAt).Milliseconds(),
					Dyed:        rm.dyed,
					ProbeMeta: map[string]string{
						"source":          "browser_probe",
						"browser_profile": profile.Name,
					},
					CreatedAt: time.Now().UTC(),
				}
				_ = store.SaveTraffic(runCtx, rec)
			}

			trafficMu.Lock()
			if len(capturedList) < 30 {
				capturedList = append(capturedList, CapturedTrafficSummary{
					TrafficID:    tid,
					Method:       rm.method,
					URL:          e.Response.URL,
					ResourceType: string(rt),
					StatusCode:   e.Response.Status,
					BodySnippet:  truncateText(respBodyStr, 400),
				})
			}
			trafficMu.Unlock()
		},
	)
	go stopNet()

	router := p.HijackRequests()
	_ = router.Add("*", "", func(h *rod.Hijack) {
		stdReq := h.Request.Req()
		reqURL := h.Request.URL()
		method := h.Request.Method()

		inScope := true
		if guard != nil {
			if vErr := guard.CheckScope(stdReq); vErr != nil {
				inScope = false
			}
		}

		if !inScope {
			// Allow only read-only public static resources (images/CSS/JS/fonts);
			// block out-of-scope writes, data fetches (XHR/Fetch/Document), and loopback/private/metadata SSRF.
			if !m.allowOutOfScopeRequest(method, h.Request.Type(), reqURL) {
				h.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
				return
			}
			h.ContinueRequest(&proto.FetchContinueRequest{})
			return
		}

		if guard != nil {
			if cErr := guard.CheckAndConsume(runCtx, stdReq); cErr != nil {
				h.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
				return
			}
		}

		dyed := false
		hdrCopy := stdReq.Header.Clone()
		if hdrCopy == nil {
			hdrCopy = make(http.Header)
		}
		if guard != nil {
			tmpReq := stdReq.Clone(runCtx)
			tmpReq.Header = hdrCopy
			dyed = guard.ApplyDye(tmpReq)
		}

		trafficMu.Lock()
		urlStr := reqURL.String()
		reqStartMap[urlStr] = append(reqStartMap[urlStr], capturedReqMeta{
			method:    method,
			url:       urlStr,
			headers:   hdrCopy,
			postData:  h.Request.Body(),
			dyed:      dyed,
			startedAt: time.Now(),
		})
		trafficMu.Unlock()

		fetchHeaders := make([]*proto.FetchHeaderEntry, 0, len(hdrCopy))
		for k, vals := range hdrCopy {
			for _, v := range vals {
				fetchHeaders = append(fetchHeaders, &proto.FetchHeaderEntry{Name: k, Value: v})
			}
		}
		h.ContinueRequest(&proto.FetchContinueRequest{Headers: fetchHeaders})
	})
	go router.Run()
	defer func() {
		_ = router.Stop()
	}()

	actionLogs := make([]string, 0, len(req.Actions)+2)

	// 5. Navigate to target URL.
	if m.live != nil && taskID != "" {
		m.live.updatePage(taskID, liveSessionID, targetURL, "", "goto "+targetURL)
	}
	if err := p.Navigate(targetURL); err != nil {
		return nil, fmt.Errorf("navigate to %s: %w", targetURL, err)
	}
	waitLoadBounded(p, timeout)
	actionLogs = append(actionLogs, fmt.Sprintf("goto %s", targetURL))
	if m.live != nil && taskID != "" {
		navURL, navTitle := targetURL, ""
		if pInfo, iErr := p.Info(); iErr == nil && pInfo != nil {
			if pInfo.URL != "" {
				navURL = pInfo.URL
			}
			navTitle = pInfo.Title
		}
		m.live.updatePage(taskID, liveSessionID, navURL, navTitle, "loaded")
		m.live.captureKeyframe(page, LiveSessionInfo{
			ID:             liveSessionID,
			TaskID:         taskID,
			URL:            navURL,
			Title:          navTitle,
			Profile:        profile.Name,
			Action:         "goto",
			ViewportWidth:  profile.ViewportWidth,
			ViewportHeight: profile.ViewportHeight,
		}, "nav_loaded", false)
	}

	// Apply post-navigation localStorage / sessionStorage mutations if requested.
	if hasWebStorageOps(req.StorageOps) {
		applyWebStorageOps(p, req.StorageOps)
		actionLogs = append(actionLogs, "applied localStorage/sessionStorage ops")
	}

	// 6. Execute L2 declarative actions.
	humanLike := strings.EqualFold(strings.TrimSpace(req.InteractionMode), "human_like")
	for idx, act := range req.Actions {
		if idx == 0 && strings.EqualFold(strings.TrimSpace(act.Type), "goto") && strings.TrimSpace(act.URL) == targetURL {
			actionLogs = append(actionLogs, "skip redundant goto "+targetURL)
			continue
		}
		actLabel := strings.TrimSpace(act.Type)
		if act.Selector != "" {
			actLabel += " " + act.Selector
		} else if act.URL != "" {
			actLabel += " " + act.URL
		}
		if m.live != nil && taskID != "" {
			m.live.updatePage(taskID, liveSessionID, "", "", actLabel)
		}
		logLine, actErr := executeAction(p, act, humanLike, timeout, guard)
		if actErr != nil {
			actionLogs = append(actionLogs, fmt.Sprintf("action[%d] %s error: %v", idx, act.Type, actErr))
			break
		}
		if logLine != "" {
			actionLogs = append(actionLogs, logLine)
		}
		if m.live != nil && taskID != "" {
			curURL, curTitle := "", ""
			if pInfo, iErr := p.Info(); iErr == nil && pInfo != nil {
				curURL = pInfo.URL
				curTitle = pInfo.Title
			}
			m.live.updatePage(taskID, liveSessionID, curURL, curTitle, logLine)
			m.live.captureKeyframe(page, LiveSessionInfo{
				ID:             liveSessionID,
				TaskID:         taskID,
				URL:            curURL,
				Title:          curTitle,
				Profile:        profile.Name,
				Action:         logLine,
				ViewportWidth:  profile.ViewportWidth,
				ViewportHeight: profile.ViewportHeight,
			}, "action_done", false)
		}
	}

	// Brief settle window so in-flight XHR/Fetch responses flush into recorder.
	select {
	case <-time.After(300 * time.Millisecond):
	case <-runCtx.Done():
	}

	// 7. Optional post-action eval_script.
	// Try expression form first so IIFEs like `(() => { return x; })()` and bare expressions
	// return their value instead of evaluating as a void statement inside a block.
	var evalResult any
	if s := strings.TrimSpace(req.EvalScript); s != "" {
		if r, eErr := p.Eval("() => (" + s + ")"); eErr == nil && r != nil {
			evalResult = r.Value.Val()
		} else if eErr != nil {
			if r2, eErr2 := p.Eval("() => { " + s + " }"); eErr2 == nil && r2 != nil {
				evalResult = r2.Value.Val()
			} else {
				evalResult = map[string]string{"eval_error": eErr2.Error()}
			}
		}
	}

	// 8. Collect page summary, fingerprint telemetry, and unredacted security state.
	info, _ := p.Info()
	finalURL := targetURL
	pageTitle := ""
	if info != nil {
		if info.URL != "" {
			finalURL = info.URL
		}
		pageTitle = info.Title
	}

	visibleText := ""
	if r, tErr := p.Eval(`() => (document.body && document.body.innerText) ? document.body.innerText.slice(0, 1500) : ''`); tErr == nil && r != nil {
		visibleText = strings.TrimSpace(r.Value.Str())
	}

	var telemetry *FingerprintTelemetry
	if observe {
		telemetry = collectTelemetry(p)
		dbgMu.Lock()
		if debuggerPauses > 0 {
			if telemetry == nil {
				telemetry = &FingerprintTelemetry{}
			}
			telemetry.AntiDebugDetected = true
			telemetry.DebuggerPausesCount = debuggerPauses
		}
		dbgMu.Unlock()
	}

	secState := collectSecurityState(p, finalURL)

	// Persist a final in-memory keyframe (and push a catch-up frame to viewers) before short-lived pages close.
	if m.live != nil && taskID != "" {
		finalAction := "probe_done"
		if len(actionLogs) > 0 {
			finalAction = actionLogs[len(actionLogs)-1]
		}
		m.live.updatePage(taskID, liveSessionID, finalURL, pageTitle, finalAction)
		m.live.captureKeyframe(page, LiveSessionInfo{
			ID:             liveSessionID,
			TaskID:         taskID,
			URL:            finalURL,
			Title:          pageTitle,
			Profile:        profile.Name,
			Action:         finalAction,
			ViewportWidth:  profile.ViewportWidth,
			ViewportHeight: profile.ViewportHeight,
		}, "probe_done", true)
		if sessID != "" {
			m.live.updatePage(taskID, liveSessionID, finalURL, pageTitle, "idle")
		}
	}

	trafficMu.Lock()
	capturedCopy := make([]CapturedTrafficSummary, len(capturedList))
	copy(capturedCopy, capturedList)
	trafficMu.Unlock()

	return &ProbeResult{
		Available:            true,
		SessionID:            sessID,
		ResolvedProfile:      profile.Name,
		FinalURL:             finalURL,
		PageTitle:            pageTitle,
		VisibleTextSnippet:   truncateText(visibleText, 1200),
		EvalResult:           evalResult,
		FingerprintTelemetry: telemetry,
		SecurityState:        secState,
		CapturedTraffic:      capturedCopy,
		ActionLogs:           actionLogs,
	}, nil
}

type capturedReqMeta struct {
	method    string
	url       string
	headers   http.Header
	postData  string
	dyed      bool
	startedAt time.Time
}

func applyPreNavStorageOps(p *rod.Page, targetURL, host string, ops StorageOps) {
	clearMode := strings.ToLower(strings.TrimSpace(ops.ClearBefore))
	switch clearMode {
	case "all":
		_ = proto.NetworkClearBrowserCookies{}.Call(p)
		_ = proto.StorageClearDataForOrigin{
			Origin:       originFromURL(targetURL),
			StorageTypes: "cookies,local_storage,indexeddb,cache_storage,service_workers",
		}.Call(p)
	case "cookies":
		_ = proto.NetworkClearBrowserCookies{}.Call(p)
	case "storage":
		_ = proto.StorageClearDataForOrigin{
			Origin:       originFromURL(targetURL),
			StorageTypes: "local_storage,indexeddb,cache_storage",
		}.Call(p)
	}

	for _, name := range ops.StripCookies {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		_ = proto.NetworkDeleteCookies{Name: name, URL: targetURL}.Call(p)
	}

	for _, c := range ops.InjectCookies {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		domain := strings.TrimSpace(c.Domain)
		if domain == "" {
			domain = strings.Split(host, ":")[0]
		}
		path := strings.TrimSpace(c.Path)
		if path == "" {
			path = "/"
		}
		_, _ = proto.NetworkSetCookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   domain,
			Path:     path,
			HTTPOnly: c.HTTPOnly,
			Secure:   c.Secure,
		}.Call(p)
	}
}

func hasWebStorageOps(ops StorageOps) bool {
	return len(ops.InjectLocalStorage) > 0 ||
		len(ops.StripLocalStorage) > 0 ||
		len(ops.InjectSessionStorage) > 0 ||
		len(ops.StripSessionStorage) > 0
}

func applyWebStorageOps(p *rod.Page, ops StorageOps) {
	payload, _ := json.Marshal(map[string]any{
		"inject_ls": ops.InjectLocalStorage,
		"strip_ls":  ops.StripLocalStorage,
		"inject_ss": ops.InjectSessionStorage,
		"strip_ss":  ops.StripSessionStorage,
	})
	_, _ = p.Eval(fmt.Sprintf(`() => {
		const ops = %s;
		for (const k of (ops.strip_ls || [])) { try { localStorage.removeItem(k); } catch (_) {} }
		for (const [k, v] of Object.entries(ops.inject_ls || {})) { try { localStorage.setItem(k, v); } catch (_) {} }
		for (const k of (ops.strip_ss || [])) { try { sessionStorage.removeItem(k); } catch (_) {} }
		for (const [k, v] of Object.entries(ops.inject_ss || {})) { try { sessionStorage.setItem(k, v); } catch (_) {} }
	}`, string(payload)))
}

func computeWaitLoadCap(totalTimeout time.Duration) time.Duration {
	if totalTimeout <= 0 {
		return 8 * time.Second
	}
	capDur := totalTimeout / 3
	if capDur > 10*time.Second {
		return 10 * time.Second
	}
	if capDur < 3*time.Second {
		if totalTimeout < 3*time.Second {
			if half := totalTimeout / 2; half > time.Second {
				return half
			}
			return time.Second
		}
		return 3 * time.Second
	}
	return capDur
}

func waitLoadBounded(p *rod.Page, totalTimeout time.Duration) {
	waitCtx, cancel := context.WithTimeout(p.GetContext(), computeWaitLoadCap(totalTimeout))
	defer cancel()
	_ = p.Context(waitCtx).WaitLoad()
}

func executeAction(p *rod.Page, act Action, humanLike bool, totalTimeout time.Duration, guard *guardrails.Guard) (string, error) {
	kind := strings.ToLower(strings.TrimSpace(act.Type))
	switch kind {
	case "goto":
		gotoURL := strings.TrimSpace(act.URL)
		if gotoURL == "" {
			return "", errors.New("goto action requires url")
		}
		parsedGoto, err := url.Parse(gotoURL)
		if err != nil || parsedGoto.Host == "" {
			return "", fmt.Errorf("invalid goto url: %q", gotoURL)
		}
		if scheme := strings.ToLower(parsedGoto.Scheme); scheme != "http" && scheme != "https" {
			return "", fmt.Errorf("unsupported goto url scheme %q (only http/https allowed)", parsedGoto.Scheme)
		}
		if guard != nil {
			preReq, _ := http.NewRequestWithContext(p.GetContext(), http.MethodGet, gotoURL, nil)
			if err := guard.CheckScope(preReq); err != nil {
				return "", err
			}
		}
		if err := p.Navigate(gotoURL); err != nil {
			return "", err
		}
		waitLoadBounded(p, totalTimeout)
		return "goto " + gotoURL, nil
	case "wait":
		if act.Selector != "" {
			if _, err := p.Element(act.Selector); err != nil {
				return "", err
			}
			return "wait selector " + act.Selector, nil
		}
		ms := act.WaitMs
		if ms <= 0 {
			ms = 500
		}
		if ms > 15000 {
			ms = 15000
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		return fmt.Sprintf("wait %dms", ms), nil
	case "fill":
		el, err := p.Element(act.Selector)
		if err != nil {
			return "", err
		}
		if humanLike {
			_ = el.Click(proto.InputMouseButtonLeft, 1)
			time.Sleep(80 * time.Millisecond)
		}
		_ = el.SelectAllText()
		if err := el.Input(act.Value); err != nil {
			return "", err
		}
		if humanLike {
			time.Sleep(120 * time.Millisecond)
		}
		return fmt.Sprintf("fill %s", act.Selector), nil
	case "click":
		el, err := p.Element(act.Selector)
		if err != nil {
			return "", err
		}
		if humanLike {
			time.Sleep(100 * time.Millisecond)
		}
		if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
			return "", err
		}
		if humanLike {
			time.Sleep(150 * time.Millisecond)
		}
		return fmt.Sprintf("click %s", act.Selector), nil
	case "press":
		if strings.EqualFold(act.Key, "enter") {
			if err := p.Keyboard.Press(input.Enter); err != nil {
				return "", err
			}
		} else if strings.EqualFold(act.Key, "tab") {
			if err := p.Keyboard.Press(input.Tab); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("press %s", act.Key), nil
	case "eval":
		if strings.TrimSpace(act.Script) == "" {
			return "", nil
		}
		_, err := p.Eval("() => { " + act.Script + " }")
		if err != nil {
			return "", err
		}
		return "eval custom script", nil
	default:
		return "", fmt.Errorf("unsupported action type %q", act.Type)
	}
}

func collectTelemetry(p *rod.Page) *FingerprintTelemetry {
	res, err := p.Eval(`() => (typeof window.__gpTelemetry === 'function') ? window.__gpTelemetry() : null`)
	if err != nil || res == nil || res.Value.Nil() {
		return nil
	}
	raw, err := json.Marshal(res.Value.Val())
	if err != nil {
		return nil
	}
	var out FingerprintTelemetry
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return &out
}

func collectSecurityState(p *rod.Page, currentURL string) *SecurityState {
	state := &SecurityState{
		LocalStorage:   make(map[string]string),
		SessionStorage: make(map[string]string),
	}

	if cRes, err := (proto.NetworkGetCookies{Urls: []string{currentURL}}).Call(p); err == nil && cRes != nil {
		cookiePairs := make([]string, 0, len(cRes.Cookies))
		for _, c := range cRes.Cookies {
			state.Cookies = append(state.Cookies, CookieSnapshot{
				Name:     c.Name,
				Value:    c.Value,
				Domain:   c.Domain,
				Path:     c.Path,
				HTTPOnly: c.HTTPOnly,
				Secure:   c.Secure,
				SameSite: string(c.SameSite),
			})
			cookiePairs = append(cookiePairs, c.Name+"="+c.Value)
		}
		state.CookieHeader = strings.Join(cookiePairs, "; ")
	}

	if sRes, err := p.Eval(`() => {
		const ls = {}, ss = {};
		try { for (let i = 0; i < localStorage.length; i++) { const k = localStorage.key(i); ls[k] = localStorage.getItem(k); } } catch (_) {}
		try { for (let i = 0; i < sessionStorage.length; i++) { const k = sessionStorage.key(i); ss[k] = sessionStorage.getItem(k); } } catch (_) {}
		return { ls, ss };
	}`); err == nil && sRes != nil && !sRes.Value.Nil() {
		raw, _ := json.Marshal(sRes.Value.Val())
		var parsed struct {
			LS map[string]string `json:"ls"`
			SS map[string]string `json:"ss"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			if parsed.LS != nil {
				state.LocalStorage = parsed.LS
			}
			if parsed.SS != nil {
				state.SessionStorage = parsed.SS
			}
		}
	}

	state.SuspectedRiskTokens = DetectSuspectedRiskTokens(state.Cookies, state.LocalStorage, state.SessionStorage)
	return state
}

func originFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Scheme + "://" + u.Host
}

func (m *Manager) allowOutOfScopeRequest(method string, resourceType proto.NetworkResourceType, reqURL *url.URL) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return false
	}

	switch resourceType {
	case proto.NetworkResourceTypeImage,
		proto.NetworkResourceTypeStylesheet,
		proto.NetworkResourceTypeScript,
		proto.NetworkResourceTypeFont:
	default:
		return false
	}

	if reqURL == nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(reqURL.Scheme))
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.TrimSpace(reqURL.Hostname())
	if host == "" {
		return false
	}
	if m != nil && m.cfg.AllowPrivateSubresources {
		return true
	}
	return !isBlockedPrivateHost(host)
}

func isBlockedPrivateHost(rawHost string) bool {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawHost), "."))
	if host == "" {
		return true
	}
	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		host == "metadata.google.internal" ||
		host == "metadata" ||
		host == "instance-data" ||
		host == "host.docker.internal" ||
		host == "gateway.docker.internal" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isPrivateOrRestrictedIP(ip)
	}
	// Block single-label internal service names (e.g. "browser", "postgres", "gatepilot-api").
	if !strings.Contains(host, ".") {
		return true
	}
	ips, err := lookupIP(host)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if isPrivateOrRestrictedIP(ip) {
			return true
		}
	}
	return false
}

func isPrivateOrRestrictedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// 0.0.0.0/8 ("this" network)
		if v4[0] == 0 {
			return true
		}
		// 100.64.0.0/10 (Carrier-Grade NAT / Tailscale / internal overlays)
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() ||
		ip.IsMulticast()
}

func truncateText(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...[truncated]"
}

func formatAcceptLanguage(locale string) string {
	// CDP Emulation.setUserAgentOverride expects comma-separated language tags without ";q="
	// weights; Chromium appends quality factors automatically when building Accept-Language.
	loc := strings.TrimSpace(locale)
	switch {
	case loc == "":
		return "en-US,en"
	case strings.EqualFold(loc, "zh-CN"):
		return "zh-CN,zh,en-US,en"
	case strings.EqualFold(loc, "en-US"):
		return "en-US,en"
	default:
		base := strings.SplitN(loc, "-", 2)[0]
		if base != "" && !strings.EqualFold(base, loc) {
			return fmt.Sprintf("%s,%s,en-US,en", loc, base)
		}
		return loc + ",en-US,en"
	}
}

func newBrowserID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
