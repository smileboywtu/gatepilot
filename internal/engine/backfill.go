package engine

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

// BackfillOptions controls idempotent target/finding backfill execution.
type BackfillOptions struct {
	DryRun bool
}

// BackfillStats summarizes records written, skipped (already present), or unparseable during backfill.
type BackfillStats struct {
	DryRun             bool     `json:"dry_run"`
	TargetsWritten     int      `json:"targets_written"`
	TargetsSkipped     int      `json:"targets_skipped"`
	TaskTargetsWritten int      `json:"task_targets_written"`
	TaskTargetsSkipped int      `json:"task_targets_skipped"`
	RunsWritten        int      `json:"runs_written"`
	RunsSkipped        int      `json:"runs_skipped"`
	FindingsWritten    int      `json:"findings_written"`
	FindingsSkipped    int      `json:"findings_skipped"`
	HistoryWritten     int      `json:"history_written"`
	HistorySkipped     int      `json:"history_skipped"`
	TaskAssetsWritten  int      `json:"task_assets_written"`
	TaskAssetsSkipped  int      `json:"task_assets_skipped"`
	Unparseable        int      `json:"unparseable"`
	Errors             []string `json:"errors,omitempty"`
}

// SummaryString formats a concise log line with written/skipped/unparseable counters.
func (s BackfillStats) SummaryString() string {
	mode := "apply"
	if s.DryRun {
		mode = "dry-run"
	}
	return fmt.Sprintf(
		"[backfill][%s] targets(write=%d,skip=%d) task_targets(write=%d,skip=%d) runs(write=%d,skip=%d) findings(write=%d,skip=%d) history(write=%d,skip=%d) task_assets(write=%d,skip=%d) unparseable=%d errors=%d",
		mode,
		s.TargetsWritten, s.TargetsSkipped,
		s.TaskTargetsWritten, s.TaskTargetsSkipped,
		s.RunsWritten, s.RunsSkipped,
		s.FindingsWritten, s.FindingsSkipped,
		s.HistoryWritten, s.HistorySkipped,
		s.TaskAssetsWritten, s.TaskAssetsSkipped,
		s.Unparseable, len(s.Errors),
	)
}

// BackfillStats returns the latest startup backfill statistics recorded by the Manager.
func (m *Manager) BackfillStats() BackfillStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.lastBackfillStats
	cp.Errors = slices.Clone(m.lastBackfillStats.Errors)
	return cp
}

// RunTargetCentricBackfill idempotently extracts historical tasks, targets, assessment_runs,
// fingerprinted findings, finding status history, and per-task asset coverage into the store.
// Running it multiple times is safe and produces zero duplicate rows.
func (m *Manager) RunTargetCentricBackfill(ctx context.Context, opts BackfillOptions) (BackfillStats, error) {
	stats := BackfillStats{DryRun: opts.DryRun}
	if m.store == nil {
		return stats, nil
	}

	m.mu.RLock()
	runners := make([]*TaskRunner, 0, len(m.taskOrder))
	for _, id := range m.taskOrder {
		if r, ok := m.tasks[id]; ok {
			runners = append(runners, r)
		}
	}
	m.mu.RUnlock()

	// Process oldest tasks first so first_seen_at / last_seen_at and source_task_id stay chronological.
	slices.SortFunc(runners, func(a, b *TaskRunner) int {
		ta := a.snapshotTask().CreatedAt
		tb := b.snapshotTask().CreatedAt
		if ta.Before(tb) {
			return -1
		}
		if tb.Before(ta) {
			return 1
		}
		return strings.Compare(a.snapshotTask().ID, b.snapshotTask().ID)
	})

	// Preload global asset graph once so we can also discover historical tested assets and orphan targets.
	var globalAssets graph.AssetGraph
	if m.graphStore != nil {
		if ag, err := m.graphStore.GetAssetGraph(ctx, defaultGlobalProjectID); err == nil {
			globalAssets = ag
		}
	}

	// Track dry-run simulated existence so dry-run stats accurately mirror a real apply pass.
	simTargets := make(map[string]bool)
	simTaskTargets := make(map[string]bool)
	simFindings := make(map[string]bool)
	simTaskAssets := make(map[string]bool)

	if opts.DryRun {
		if existingTargets, err := m.store.ListTargets(ctx); err == nil {
			for _, t := range existingTargets {
				simTargets[t.MainDomain] = true
				if tts, err := m.store.ListTaskTargetsByTarget(ctx, t.ID); err == nil {
					for _, tt := range tts {
						simTaskTargets[tt.TaskID+"|"+tt.TargetID] = true
					}
				}
			}
		}
		if existingFindings, err := m.store.ListCentralFindings(ctx, db.FindingQuery{}); err == nil {
			for _, f := range existingFindings {
				simFindings[f.Fingerprint] = true
			}
		}
	}

	for _, r := range runners {
		t := r.snapshotTask()
		mainDomain, host := db.ExtractMainDomain(t.TargetURL)
		if mainDomain == "" {
			stats.Unparseable++
			log.Printf("[backfill] skip task %s: unable to parse main_domain from target_url=%q", t.ID, t.TargetURL)
			continue
		}
		targetID := db.DeterministicTargetID(mainDomain)

		hosts := collectHostsForMainDomain(mainDomain, host, t.AllowedHosts)
		lastSeen := t.CreatedAt
		if t.FinishedAt != nil && t.FinishedAt.After(lastSeen) {
			lastSeen = *t.FinishedAt
		} else if t.StartedAt != nil && t.StartedAt.After(lastSeen) {
			lastSeen = *t.StartedAt
		}
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}
		firstSeen := t.CreatedAt
		if firstSeen.IsZero() {
			firstSeen = lastSeen
		}

		lastSummary := strings.TrimSpace(t.WrapupSummary)
		if lastSummary == "" && t.Status == TaskStatusCompleted {
			lastSummary = fmt.Sprintf("任务完成，防御评分 %d/100", t.Score)
		}

		tgtRec := db.TargetRecord{
			ID:          targetID,
			MainDomain:  mainDomain,
			Company:     strings.TrimSpace(t.Company),
			Hosts:       hosts,
			FirstSeenAt: firstSeen,
			LastSeenAt:  lastSeen,
			LastTaskID:  t.ID,
			LastScore:   t.Score,
			LastSummary: lastSummary,
			CreatedAt:   firstSeen,
		}

		if opts.DryRun {
			if simTargets[mainDomain] {
				stats.TargetsSkipped++
			} else {
				stats.TargetsWritten++
				simTargets[mainDomain] = true
			}
			ttKey := t.ID + "|" + targetID
			if simTaskTargets[ttKey] {
				stats.TaskTargetsSkipped++
			} else {
				stats.TaskTargetsWritten++
				simTaskTargets[ttKey] = true
			}
			stats.RunsWritten++
		} else {
			r.mu.Lock()
			r.task.TargetID = targetID
			r.task.MainDomain = mainDomain
			r.mu.Unlock()

			if _, created, err := m.store.UpsertTarget(ctx, tgtRec); err != nil {
				stats.Errors = append(stats.Errors, fmt.Sprintf("target %s: %v", mainDomain, err))
				continue
			} else if created {
				stats.TargetsWritten++
			} else {
				stats.TargetsSkipped++
			}

			if created, err := m.store.UpsertTaskTarget(ctx, db.TaskTargetRecord{
				TaskID:     t.ID,
				TargetID:   targetID,
				MainDomain: mainDomain,
				Host:       host,
				TargetURL:  t.TargetURL,
				CoveredAt:  lastSeen,
			}); err != nil {
				stats.Errors = append(stats.Errors, fmt.Sprintf("task_target %s: %v", t.ID, err))
			} else if created {
				stats.TaskTargetsWritten++
			} else {
				stats.TaskTargetsSkipped++
			}

			startedAt := firstSeen
			if t.StartedAt != nil && !t.StartedAt.IsZero() {
				startedAt = *t.StartedAt
			}
			if created, err := m.store.UpsertAssessmentRun(ctx, db.AssessmentRunRecord{
				ID:           t.ID,
				ProjectID:    nonEmptyStr(t.ProjectID, defaultGlobalProjectID),
				Status:       string(t.Status),
				Score:        t.Score,
				RequestsUsed: t.RequestsUsed,
				StartedAt:    startedAt,
				FinishedAt:   t.FinishedAt,
			}); err != nil {
				stats.Errors = append(stats.Errors, fmt.Sprintf("run %s: %v", t.ID, err))
			} else if created {
				stats.RunsWritten++
			} else {
				stats.RunsSkipped++
			}
		}

		// Backfill findings for this task.
		findings := r.snapshotFindings()
		for idx, f := range findings {
			cf := buildCentralFindingFromTask(t, targetID, mainDomain, f)
			if cf.Fingerprint == "" {
				stats.Unparseable++
				continue
			}
			if opts.DryRun {
				if simFindings[cf.Fingerprint] {
					stats.FindingsSkipped++
				} else {
					stats.FindingsWritten++
					simFindings[cf.Fingerprint] = true
					stats.HistoryWritten++
				}
				continue
			}

			stored, created, err := m.store.UpsertCentralFinding(ctx, cf)
			if err != nil {
				stats.Errors = append(stats.Errors, fmt.Sprintf("finding %s: %v", f.ID, err))
				continue
			}
			if created {
				stats.FindingsWritten++
			} else {
				stats.FindingsSkipped++
			}

			// Sync canonical fingerprint/target fields back onto in-memory task finding.
			r.mu.Lock()
			if idx < len(r.findings) && r.findings[idx].ID == f.ID {
				r.findings[idx].TargetID = targetID
				r.findings[idx].MainDomain = mainDomain
				r.findings[idx].Fingerprint = stored.Fingerprint
				r.findings[idx].VulnType = stored.VulnType
			}
			r.mu.Unlock()

			// Idempotent initial status history record.
			histCreated, hErr := m.store.RecordFindingStatusHistory(ctx, db.FindingStatusHistoryRecord{
				ID:         db.DeterministicHistoryID(stored.ID, t.ID, "init", stored.Status),
				FindingID:  stored.ID,
				TaskID:     t.ID,
				FromStatus: "",
				ToStatus:   stored.Status,
				Reason:     "历史任务回填初始状态",
				ChangedBy:  "backfill",
				CreatedAt:  stored.FirstSeenAt,
			})
			if hErr != nil {
				stats.Errors = append(stats.Errors, fmt.Sprintf("history %s: %v", stored.ID, hErr))
			} else if histCreated {
				stats.HistoryWritten++
			} else {
				stats.HistorySkipped++
			}
		}

		// Backfill per-task asset coverage (task_assets) from task anchors, node metadata, and legacy global asset task_id.
		testedAssetIDs := r.collectHistoricalTestedAssetIDs(globalAssets)
		if opts.DryRun {
			existingTA, _ := m.store.ListTaskTestedAssets(ctx, t.ID)
			for aid := range testedAssetIDs {
				key := t.ID + "|" + aid
				if existingTA[aid] || simTaskAssets[key] {
					stats.TaskAssetsSkipped++
				} else {
					stats.TaskAssetsWritten++
					simTaskAssets[key] = true
				}
			}
		} else {
			testedAt := lastSeen
			for aid := range testedAssetIDs {
				created, err := m.store.UpsertTaskAsset(ctx, db.TaskAssetRecord{
					TaskID:   t.ID,
					AssetID:  aid,
					TargetID: targetID,
					Tested:   true,
					TestedAt: &testedAt,
				})
				if err != nil {
					stats.Errors = append(stats.Errors, fmt.Sprintf("task_asset %s/%s: %v", t.ID, aid, err))
				} else if created {
					stats.TaskAssetsWritten++
				} else {
					stats.TaskAssetsSkipped++
				}
			}
			// Hydrate task's in-memory tested asset map from store.
			if loadedTested, err := m.store.ListTaskTestedAssets(ctx, t.ID); err == nil {
				r.mu.Lock()
				if r.taskTestedAssets == nil {
					r.taskTestedAssets = make(map[string]bool)
				}
				for aid := range loadedTested {
					r.taskTestedAssets[aid] = true
				}
				r.mu.Unlock()
			}
		}
	}

	// Also aggregate any additional subdomains/targets from global asset_nodes (e.g. manually imported assets).
	assetHostsByDomain := make(map[string][]string)
	assetCompanyByDomain := make(map[string]string)
	for _, n := range globalAssets.Nodes {
		if n.NodeType != graph.NodeTypeDomain && n.NodeType != graph.NodeTypeURL && n.NodeType != graph.NodeTypeEndpoint && n.NodeType != graph.NodeTypeEntryPoint {
			continue
		}
		rawHost := assetDomain(n)
		if rawHost == "" {
			rawHost = metaString(n.Metadata, "url")
		}
		md, h := db.ExtractMainDomain(rawHost)
		if md == "" {
			continue
		}
		if h != "" {
			assetHostsByDomain[md] = append(assetHostsByDomain[md], h)
		}
		if c := assetCompany(n); c != "" && assetCompanyByDomain[md] == "" {
			assetCompanyByDomain[md] = c
		}
	}
	for md, hosts := range assetHostsByDomain {
		if opts.DryRun {
			if simTargets[md] {
				stats.TargetsSkipped++
			} else {
				stats.TargetsWritten++
				simTargets[md] = true
			}
			continue
		}
		_, created, err := m.store.UpsertTarget(ctx, db.TargetRecord{
			ID:         db.DeterministicTargetID(md),
			MainDomain: md,
			Company:    assetCompanyByDomain[md],
			Hosts:      db.MergeUniqueStrings(nil, hosts),
		})
		if err != nil {
			stats.Errors = append(stats.Errors, fmt.Sprintf("asset target %s: %v", md, err))
		} else if created {
			stats.TargetsWritten++
		} else {
			stats.TargetsSkipped++
		}
	}

	log.Print(stats.SummaryString())
	if !opts.DryRun {
		m.mu.Lock()
		m.lastBackfillStats = stats
		m.mu.Unlock()
	}
	return stats, nil
}

func (r *TaskRunner) collectHistoricalTestedAssetIDs(globalAssets graph.AssetGraph) map[string]bool {
	out := make(map[string]bool)
	r.mu.RLock()
	taskID := r.task.ID
	for _, anc := range r.anchors {
		if strings.TrimSpace(anc.AssetID) != "" {
			out[strings.TrimSpace(anc.AssetID)] = true
		}
	}
	for _, n := range r.nodes {
		if aid := metaString(n.Metadata, "asset_id"); aid != "" {
			out[aid] = true
		}
		for _, aid := range metaStringSlice(n.Metadata, "asset_ids") {
			if strings.TrimSpace(aid) != "" {
				out[strings.TrimSpace(aid)] = true
			}
		}
	}
	for _, f := range r.findings {
		if strings.TrimSpace(f.AssetID) != "" {
			out[strings.TrimSpace(f.AssetID)] = true
		}
	}
	for aid, ok := range r.taskTestedAssets {
		if ok && strings.TrimSpace(aid) != "" {
			out[aid] = true
		}
	}
	r.mu.RUnlock()

	for _, an := range globalAssets.Nodes {
		if metaString(an.Metadata, "task_id") == taskID && isLegacyAssetMetadataTested(an) {
			out[an.ID] = true
		}
	}
	return out
}

func buildCentralFindingFromTask(t Task, targetID, mainDomain string, f Finding) db.CentralFinding {
	host, path, paramName := db.ExtractFindingLocation(t.TargetURL, f.EntryPoint, f.Summary)
	if host == "" {
		_, host = db.ExtractMainDomain(t.TargetURL)
	}
	vulnType := strings.TrimSpace(f.VulnType)
	if vulnType == "" {
		vulnType = db.InferVulnType(f.Title, f.Summary, f.EntryPoint, f.AuthMethod)
	}
	fp := strings.TrimSpace(f.Fingerprint)
	if fp == "" {
		fp = db.ComputeFindingFingerprint(host, path, paramName, vulnType)
	}
	status := db.NormalizeFindingStatus(f.RetestStatus)
	sev := db.NormalizeFindingSeverity(f.Severity)
	createdAt := f.CreatedAt
	if createdAt.IsZero() {
		createdAt = t.CreatedAt
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	lastSeen := createdAt
	if f.RetestedAt != nil && f.RetestedAt.After(lastSeen) {
		lastSeen = *f.RetestedAt
	}
	evItems := []db.FindingEvidenceItem{
		{
			TaskID:     t.ID,
			TrafficIDs: db.MergeUniqueStrings(nil, f.EvidenceIDs),
			Summary:    strings.TrimSpace(f.Summary),
			RecordedAt: createdAt,
		},
	}

	return db.CentralFinding{
		ID:           f.ID,
		ProjectID:    nonEmptyStr(f.ProjectID, nonEmptyStr(t.ProjectID, defaultGlobalProjectID)),
		RunID:        t.ID,
		TargetID:     targetID,
		MainDomain:   mainDomain,
		Host:         host,
		Path:         path,
		ParamName:    paramName,
		VulnType:     vulnType,
		Fingerprint:  fp,
		Status:       status,
		RetestStatus: status,
		Severity:     sev,
		Title:        strings.TrimSpace(f.Title),
		EntryPoint:   strings.TrimSpace(f.EntryPoint),
		AuthMethod:   strings.TrimSpace(f.AuthMethod),
		Summary:      strings.TrimSpace(f.Summary),
		Remediation:  strings.TrimSpace(f.Remediation),
		AssetID:      strings.TrimSpace(f.AssetID),
		SourceTaskID: t.ID,
		LastTaskID:   t.ID,
		VerifyCount:  1,
		EvidenceIDs:  db.MergeUniqueStrings(nil, f.EvidenceIDs),
		Evidence:     evItems,
		RetestNote:   strings.TrimSpace(f.RetestNote),
		FirstSeenAt:  createdAt,
		LastSeenAt:   lastSeen,
		RetestedAt:   f.RetestedAt,
		CreatedAt:    createdAt,
	}
}

func collectHostsForMainDomain(mainDomain, primaryHost string, allowedHosts []string) []string {
	out := make([]string, 0, len(allowedHosts)+1)
	if primaryHost != "" {
		out = append(out, primaryHost)
	}
	for _, h := range allowedHosts {
		h = strings.TrimSpace(h)
		if h == "" || strings.HasPrefix(h, "*.") {
			continue
		}
		md, normHost := db.ExtractMainDomain(h)
		if md == mainDomain && normHost != "" {
			out = append(out, normHost)
		}
	}
	return db.MergeUniqueStrings(nil, out)
}

func nonEmptyStr(val, fallback string) string {
	if strings.TrimSpace(val) != "" {
		return strings.TrimSpace(val)
	}
	return fallback
}

func isLegacyAssetMetadataTested(n graph.AssetNode) bool {
	if n.Metadata == nil {
		return false
	}
	if b, ok := n.Metadata["tested"].(bool); ok {
		return b
	}
	return false
}
