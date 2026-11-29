package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const (
	DefaultColdDebounceRounds = 6
	DefaultColdMinBlockSize   = 2
	DefaultColdMinorThreshold = 20
	DefaultColdMajorThreshold = 8
	DefaultColdCooldown       = 60 * time.Second
)

// ColdParams controls hot/cold reachability debounce, connected block sizing,
// and background Minor/Major compaction trigger thresholds.
type ColdParams struct {
	DebounceRounds int           // R: planner rounds a node must remain cold before eligible (default 6)
	MinBlockSize   int           // K: minimum connected cold component size to fold (default 2)
	MinorThreshold int           // N: uncovered eligible cold nodes to trigger Minor compaction (default 20)
	MajorThreshold int           // M: active digest nodes to trigger Major compaction (default 8)
	Cooldown       time.Duration // minimum interval between background compactions (default 60s)
}

// DefaultColdParams returns the canonical default cold-graph compaction parameters.
func DefaultColdParams() ColdParams {
	return ColdParams{
		DebounceRounds: DefaultColdDebounceRounds,
		MinBlockSize:   DefaultColdMinBlockSize,
		MinorThreshold: DefaultColdMinorThreshold,
		MajorThreshold: DefaultColdMajorThreshold,
		Cooldown:       DefaultColdCooldown,
	}
}

// Normalize fills zero/negative fields with safe defaults.
func (p ColdParams) Normalize() ColdParams {
	out := p
	if out.DebounceRounds <= 0 {
		out.DebounceRounds = DefaultColdDebounceRounds
	}
	if out.MinBlockSize <= 0 {
		out.MinBlockSize = DefaultColdMinBlockSize
	}
	if out.MinorThreshold <= 0 {
		out.MinorThreshold = DefaultColdMinorThreshold
	}
	if out.MajorThreshold <= 0 {
		out.MajorThreshold = DefaultColdMajorThreshold
	}
	if out.Cooldown <= 0 {
		out.Cooldown = DefaultColdCooldown
	}
	return out
}

// ColdBlock represents a connected component of eligible cold exploration nodes
// ready to be folded into a single digest node.
type ColdBlock struct {
	MemberIDs   []string
	Members     []ExplorationNode
	ContentHash string
}

// HotColdReport summarizes a single hot/cold reachability analysis pass.
type HotColdReport struct {
	HotSet           map[string]bool
	StructuralCold   map[string]bool
	EligibleCold     map[string]bool
	CoveredByDigest  map[string]string
	ActiveDigests    []ExplorationNode
	UncoveredCount   int
	ActiveDigestCnt  int
}

// IsActiveDigest reports whether n is an active (non-superseded) digest node.
func IsActiveDigest(n ExplorationNode) bool {
	if n.NodeType != NodeTypeDigest {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(n.Status))
	return st != "superseded" && st != "archived"
}

// IsNodeLiveSeed reports whether n is directly hot (an active intent, active goal,
// confirmed finding, or human hint).
func IsNodeLiveSeed(n ExplorationNode) bool {
	st := strings.ToLower(strings.TrimSpace(n.Status))
	switch n.NodeType {
	case NodeTypeFinding, NodeTypeHint:
		return true
	case NodeTypeDigest:
		return false
	case NodeTypeIntent:
		switch st {
		case "done", "completed", "failed", "cancelled", "canceled", "timed_out":
			return false
		default: // open, queued, running, paused, ""
			return true
		}
	case NodeTypeGoal:
		switch st {
		case "proven", "done", "completed", "failed", "cancelled", "canceled":
			return false
		default: // pending, open, active, running, paused, ""
			return true
		}
	default:
		return false
	}
}

// isCausalEdge reports whether an edge represents a primary causal relation
// (explicitly ignoring derived "covers" edges from digest nodes).
func isCausalEdge(rel string) bool {
	switch strings.ToLower(strings.TrimSpace(rel)) {
	case EdgeSpawns, EdgeYields, EdgeDerivedFrom, EdgeProves:
		return true
	default:
		return false
	}
}

// ComputeHotSet computes the set of hot exploration node IDs:
// all active intents (open/queued/running/paused), active goals, findings, hints,
// and all their upstream causal ancestors via spawns/yields/derived_from/proves
// (ignoring derived covers edges).
func ComputeHotSet(nodes []ExplorationNode, edges []ExplorationEdge) map[string]bool {
	nodeExists := make(map[string]bool, len(nodes))
	hot := make(map[string]bool, len(nodes))
	queue := make([]string, 0, len(nodes))

	for _, n := range nodes {
		nodeExists[n.ID] = true
		if IsNodeLiveSeed(n) {
			hot[n.ID] = true
			queue = append(queue, n.ID)
		}
	}

	// Build child -> upstream ancestors adjacency over causal edges only.
	parents := make(map[string][]string, len(edges))
	for _, e := range edges {
		if !nodeExists[e.Source] || !nodeExists[e.Target] {
			continue
		}
		rel := strings.ToLower(strings.TrimSpace(e.Relation))
		switch rel {
		case EdgeSpawns, EdgeYields, EdgeProves:
			// Source is upstream of Target (e.g., goal spawns intent, intent yields fact/finding, fact proves goal).
			parents[e.Target] = append(parents[e.Target], e.Source)
		case EdgeDerivedFrom:
			// Source is derived from Target (Target is upstream ancestor of Source).
			parents[e.Source] = append(parents[e.Source], e.Target)
		case EdgeCovers:
			// Explicitly ignored for hot/cold causal reachability.
		}
	}

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		for _, anc := range parents[cur] {
			if !hot[anc] {
				hot[anc] = true
				queue = append(queue, anc)
			}
		}
	}
	return hot
}

// ComputeDigestCoverage returns all active digest nodes and a map of memberID -> active digestID.
func ComputeDigestCoverage(nodes []ExplorationNode, edges []ExplorationEdge) ([]ExplorationNode, map[string]string) {
	activeDigests := make([]ExplorationNode, 0)
	activeIDs := make(map[string]bool)
	for _, n := range nodes {
		if IsActiveDigest(n) {
			activeDigests = append(activeDigests, n)
			activeIDs[n.ID] = true
		}
	}

	coveredBy := make(map[string]string)
	for _, e := range edges {
		if strings.EqualFold(strings.TrimSpace(e.Relation), EdgeCovers) && activeIDs[e.Source] {
			coveredBy[e.Target] = e.Source
		}
	}
	for _, d := range activeDigests {
		for _, mid := range metaStringSlice(d.Metadata, "member_ids") {
			if _, exists := coveredBy[mid]; !exists {
				coveredBy[mid] = d.ID
			}
		}
	}
	return activeDigests, coveredBy
}

// UpdateColdStamps updates coldSince (and each node's metadata["cold_since_round"]) in place:
// - Nodes in hotSet have their cold stamp immediately cleared.
// - Non-hot, non-digest nodes are marked structurally cold and stamped with roundNo if not already stamped.
// Returns the StructuralCold node ID set.
func UpdateColdStamps(nodes []ExplorationNode, hotSet map[string]bool, coldSince map[string]int, roundNo int) map[string]bool {
	present := make(map[string]bool, len(nodes))
	structuralCold := make(map[string]bool)

	for i := range nodes {
		id := nodes[i].ID
		present[id] = true
		if nodes[i].NodeType == NodeTypeDigest {
			delete(coldSince, id)
			continue
		}
		if hotSet[id] {
			delete(coldSince, id)
			if nodes[i].Metadata != nil {
				delete(nodes[i].Metadata, "cold_since_round")
			}
			continue
		}

		structuralCold[id] = true
		stamped, exists := coldSince[id]
		if !exists || stamped <= 0 {
			stamped = roundNo
			coldSince[id] = stamped
		}
		if nodes[i].Metadata == nil {
			nodes[i].Metadata = make(map[string]any)
		}
		nodes[i].Metadata["cold_since_round"] = stamped
	}

	// Prune stamps for nodes no longer in the graph.
	for id := range coldSince {
		if !present[id] {
			delete(coldSince, id)
		}
	}
	return structuralCold
}

// ComputeEligibleCold returns the subset of structuralCold nodes that have been
// continuously cold for at least debounceRounds planner rounds.
func ComputeEligibleCold(structuralCold map[string]bool, coldSince map[string]int, roundNo int, debounceRounds int) map[string]bool {
	eligible := make(map[string]bool)
	for id := range structuralCold {
		stamped, ok := coldSince[id]
		if !ok || stamped <= 0 {
			continue
		}
		if roundNo-stamped >= debounceRounds {
			eligible[id] = true
		}
	}
	return eligible
}

// AnalyzeHotCold runs a complete hot/cold pass, updating coldSince and node metadata stamps,
// and returning coverage and eligibility counts.
func AnalyzeHotCold(
	nodes []ExplorationNode,
	edges []ExplorationEdge,
	coldSince map[string]int,
	roundNo int,
	params ColdParams,
) HotColdReport {
	p := params.Normalize()
	hotSet := ComputeHotSet(nodes, edges)
	structuralCold := UpdateColdStamps(nodes, hotSet, coldSince, roundNo)
	eligibleCold := ComputeEligibleCold(structuralCold, coldSince, roundNo, p.DebounceRounds)
	activeDigests, coveredBy := ComputeDigestCoverage(nodes, edges)

	uncovered := 0
	for id := range eligibleCold {
		if _, covered := coveredBy[id]; !covered {
			uncovered++
		}
	}
	return HotColdReport{
		HotSet:          hotSet,
		StructuralCold:  structuralCold,
		EligibleCold:    eligibleCold,
		CoveredByDigest: coveredBy,
		ActiveDigests:   activeDigests,
		UncoveredCount:  uncovered,
		ActiveDigestCnt: len(activeDigests),
	}
}

// ComputeColdBlockHash computes a deterministic SHA-256 hex digest over sorted members'
// IDs, types, statuses, labels, and summaries so unchanged cold blocks reuse existing digests.
func ComputeColdBlockHash(members []ExplorationNode) string {
	sorted := make([]ExplorationNode, len(members))
	copy(sorted, members)
	slices.SortFunc(sorted, func(a, b ExplorationNode) int {
		return strings.Compare(a.ID, b.ID)
	})

	h := sha256.New()
	for _, m := range sorted {
		_, _ = h.Write([]byte(m.ID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.NodeType))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.Status))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.Label))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.Summary))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// GroupColdBlocks partitions candidate cold nodes into undirected connected components
// over primary causal edges (ignoring covers edges), filtering to components with
// size >= minBlockSize, with deterministic ordering and content-hash signatures.
func GroupColdBlocks(
	nodes []ExplorationNode,
	edges []ExplorationEdge,
	candidates map[string]bool,
	minBlockSize int,
) []ColdBlock {
	if minBlockSize <= 0 {
		minBlockSize = DefaultColdMinBlockSize
	}
	if len(candidates) < minBlockSize {
		return nil
	}

	nodeByID := make(map[string]ExplorationNode, len(candidates))
	candIDs := make([]string, 0, len(candidates))
	for _, n := range nodes {
		if candidates[n.ID] {
			nodeByID[n.ID] = n
			candIDs = append(candIDs, n.ID)
		}
	}
	if len(candIDs) < minBlockSize {
		return nil
	}
	slices.Sort(candIDs)

	adj := make(map[string][]string, len(candIDs))
	for _, e := range edges {
		if !isCausalEdge(e.Relation) {
			continue
		}
		if !candidates[e.Source] || !candidates[e.Target] {
			continue
		}
		if e.Source == e.Target {
			continue
		}
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}

	visited := make(map[string]bool, len(candIDs))
	blocks := make([]ColdBlock, 0)
	for _, start := range candIDs {
		if visited[start] {
			continue
		}
		comp := make([]string, 0)
		queue := []string{start}
		visited[start] = true
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			comp = append(comp, cur)
			for _, nxt := range adj[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		if len(comp) < minBlockSize {
			continue
		}
		slices.Sort(comp)
		members := make([]ExplorationNode, 0, len(comp))
		for _, id := range comp {
			members = append(members, nodeByID[id])
		}
		blocks = append(blocks, ColdBlock{
			MemberIDs:   comp,
			Members:     members,
			ContentHash: ComputeColdBlockHash(members),
		})
	}

	slices.SortFunc(blocks, func(a, b ColdBlock) int {
		return strings.Compare(a.MemberIDs[0], b.MemberIDs[0])
	})
	return blocks
}
