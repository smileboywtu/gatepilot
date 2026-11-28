package playbook

import (
	"fmt"
	"math"
	"strings"
)

const (
	pb07ID   = "PB-07"
	pb07Name = "Multi-Entry Weakest-Link Comparison & Defense Score"
)

// EvaluateComparison implements PB-07: builds the EntryPoint × AuthMethod defense
// matrix, computes per-entry and overall defense scores (0–100), identifies the
// weakest link, and flags entries significantly weaker than the strongest entry.
func EvaluateComparison(entries []EntryPoint, results []PlaybookResult) (PlaybookResult, []MatrixCell, int, string) {
	byEntry := make(map[string][]PlaybookResult, len(entries))
	for _, r := range results {
		if r.PlaybookID == pb07ID {
			continue
		}
		byEntry[r.EntryPointID] = append(byEntry[r.EntryPointID], r)
	}

	matrix := make([]MatrixCell, 0, len(entries))
	strongestScore := -1
	strongestID := ""
	weakestScore := 101
	weakestID := ""
	scoreSum := 0

	for _, entry := range entries {
		entryResults := byEntry[entry.ID]
		cell := MatrixCell{
			EntryPointID:     entry.ID,
			EntryName:        entry.Name,
			EntryType:        entry.EntryType,
			AuthMethod:       entry.AuthMethod,
			PlaybookStatuses: make(map[string]string, len(entryResults)),
		}

		applicable := 0
		earned := 0.0
		for _, r := range entryResults {
			cell.PlaybookStatuses[r.PlaybookID] = r.Status
			switch r.Status {
			case StatusBlocked:
				cell.Blocked++
				applicable++
				earned += 1.0
			case StatusWeak:
				cell.Weak++
				applicable++
				earned += 0.5
			case StatusBypassed:
				cell.Bypassed++
				applicable++
			}
		}

		if applicable > 0 {
			cell.Score = int(math.Round((earned / float64(applicable)) * 100))
		} else {
			cell.Score = 100
		}

		scoreSum += cell.Score
		if cell.Score > strongestScore {
			strongestScore = cell.Score
			strongestID = entry.ID
		}
		if cell.Score < weakestScore {
			weakestScore = cell.Score
			weakestID = entry.ID
		}

		matrix = append(matrix, cell)
	}

	if len(matrix) == 0 {
		return PlaybookResult{
			PlaybookID:   pb07ID,
			PlaybookName: pb07Name,
			EntryPointID: "all",
			AuthMethod:   "all",
			Status:       StatusSkipped,
			Severity:     SeverityInfo,
			Summary:      "No entry points provided for comparison.",
			Metrics:      map[string]any{},
		}, matrix, 0, ""
	}

	weakEntries := make([]string, 0)
	for i := range matrix {
		if matrix[i].EntryPointID == weakestID {
			matrix[i].IsWeakestLink = true
		}
		if strongestScore-matrix[i].Score >= 25 || matrix[i].Score < 50 {
			weakEntries = append(weakEntries, fmt.Sprintf("%s (score=%d)", matrix[i].EntryPointID, matrix[i].Score))
		}
	}

	avgScore := float64(scoreSum) / float64(len(matrix))
	// Barrel-theory weighted score: weakest link dominates (70%) with portfolio average (30%).
	overallScore := int(math.Round(0.7*float64(weakestScore) + 0.3*avgScore))
	if overallScore < 0 {
		overallScore = 0
	}
	if overallScore > 100 {
		overallScore = 100
	}

	scoreGap := strongestScore - weakestScore
	pb07 := PlaybookResult{
		PlaybookID:   pb07ID,
		PlaybookName: pb07Name,
		EntryPointID: weakestID,
		AuthMethod:   "all",
		Metrics: map[string]any{
			"overall_score":   overallScore,
			"strongest_entry": strongestID,
			"strongest_score": strongestScore,
			"weakest_entry":   weakestID,
			"weakest_score":   weakestScore,
			"score_gap":       scoreGap,
			"weak_entries":    weakEntries,
		},
	}

	switch {
	case scoreGap >= 25 || weakestScore < 50:
		pb07.Status = StatusBypassed
		pb07.Severity = SeverityHigh
		pb07.Summary = fmt.Sprintf("Weakest link identified: %s (score %d/100) trails strongest entry %s (score %d/100) by %d points; weak entries: %s.",
			weakestID, weakestScore, strongestID, strongestScore, scoreGap, strings.Join(weakEntries, ", "))
		pb07.Remediation = "Align all registration entries (H5, web, legacy APIs, email) to the same baseline defense policy as the strongest entry (real-IP limits, device attestation, anti-bot verification, and canonical identity dedup)."
	case scoreGap >= 15 || weakestScore < 80:
		pb07.Status = StatusWeak
		pb07.Severity = SeverityMedium
		pb07.Summary = fmt.Sprintf("Moderate defense disparity: weakest entry %s (score %d/100) vs strongest %s (score %d/100).",
			weakestID, weakestScore, strongestID, strongestScore)
		pb07.Remediation = "Harden lower-scoring registration entries to close defense gaps."
	default:
		pb07.Status = StatusBlocked
		pb07.Severity = SeverityInfo
		pb07.Summary = fmt.Sprintf("Consistent defense posture across all %d entries (overall score %d/100, weakest %s=%d).",
			len(matrix), overallScore, weakestID, weakestScore)
		pb07.Remediation = "No action required; defense posture is balanced across entries."
	}

	return pb07, matrix, overallScore, weakestID
}
