package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/grexie/recall/pkg/protocol"
)

// Recall executes hybrid search: BM25 (FTS5) + Vector Similarity + 1–2 hop graph expansion,
// tightly packed within req.MaxTokens.
func (s *Store) Recall(ctx context.Context, req protocol.RecallRequest) (protocol.RecallResponse, error) {
	start := time.Now()
	budget := req.MaxTokens
	if budget <= 0 {
		budget = 2048
	}
	query := strings.TrimSpace(req.Query)

	qVec, _ := s.embedder.Embed(ctx, query)

	s.mu.RLock()
	defer s.mu.RUnlock()

	type candidate struct {
		node        protocol.Node
		bm25        float64
		vector      float64
		graph       float64
		hopDepth    int
		hopPath     []string
		isSeedMatch bool
	}

	cands := make(map[string]*candidate)
	ensureCand := func(id string) *candidate {
		if c, ok := cands[id]; ok {
			return c
		}
		n, err := s.getNodeLocked(id)
		if err != nil {
			return nil
		}
		if !nodeVisible(n, req.Namespace, req.IncludeHistory, req.AtTime) {
			return nil
		}
		c := &candidate{node: n}
		cands[id] = c
		return c
	}

	// 1. BM25 (FTS5) full-text search
	if ftsQuery := buildFTSQuery(query); ftsQuery != "" {
		var (
			rows *sql.Rows
			err  error
		)
		if req.Namespace != "" {
			rows, err = s.db.Query(`
				SELECT node_id, bm25(nodes_fts) AS rank
				FROM nodes_fts
				WHERE nodes_fts MATCH ? AND namespace = ?
				ORDER BY rank ASC
				LIMIT 60
			`, ftsQuery, req.Namespace)
		} else {
			rows, err = s.db.Query(`
				SELECT node_id, bm25(nodes_fts) AS rank
				FROM nodes_fts
				WHERE nodes_fts MATCH ?
				ORDER BY rank ASC
				LIMIT 60
			`, ftsQuery)
		}
		if err == nil {
			type bm25Row struct {
				id   string
				rank float64
			}
			var ftsHits []bm25Row
			for rows.Next() {
				var id string
				var rawRank float64
				if err := rows.Scan(&id, &rawRank); err == nil {
					ftsHits = append(ftsHits, bm25Row{id: id, rank: rawRank})
				}
			}
			_ = rows.Close()
			for _, fh := range ftsHits {
				if c := ensureCand(fh.id); c != nil {
					score := 1.0 / (1.0 + math.Exp(fh.rank*0.5+0.2))
					if fh.rank <= 0 {
						score = math.Min(1.0, (-fh.rank)/(-fh.rank+2.5))
					}
					if score < 0.05 {
						score = 0.05
					}
					c.bm25 = score
					c.isSeedMatch = true
				}
			}
		}
	}

	// 2. Embedded vector cosine similarity
	if query != "" && len(qVec) > 0 {
		var (
			rows *sql.Rows
			err  error
		)
		if req.Namespace != "" {
			rows, err = s.db.Query(`
				SELECT v.node_id, v.vec
				FROM node_vectors v
				JOIN nodes n ON n.id = v.node_id
				WHERE n.namespace = ? AND n.review_status = 'approved'
			`, req.Namespace)
		} else {
			rows, err = s.db.Query(`
				SELECT v.node_id, v.vec
				FROM node_vectors v
				JOIN nodes n ON n.id = v.node_id
				WHERE n.review_status = 'approved'
			`)
		}
		if err == nil {
			type vecHit struct {
				id  string
				sim float64
			}
			var vHits []vecHit
			for rows.Next() {
				var id string
				var raw []byte
				if err := rows.Scan(&id, &raw); err == nil {
					vec := decodeVector(raw)
					sim := cosineSimilarity(qVec, vec)
					if sim >= 0.08 {
						vHits = append(vHits, vecHit{id: id, sim: sim})
					}
				}
			}
			_ = rows.Close()
			for _, vh := range vHits {
				if c := ensureCand(vh.id); c != nil {
					c.vector = vh.sim
					c.isSeedMatch = true
				}
			}
		}
	}

	// Fallback for empty query: return recent active nodes so playground browsing feels responsive.
	if query == "" {
		var (
			rows *sql.Rows
			err  error
		)
		if req.Namespace != "" {
			rows, err = s.db.Query(`
				SELECT id FROM nodes WHERE namespace = ? AND review_status = 'approved'
				ORDER BY created_at DESC LIMIT 30
			`, req.Namespace)
		} else {
			rows, err = s.db.Query(`
				SELECT id FROM nodes WHERE review_status = 'approved'
				ORDER BY created_at DESC LIMIT 30
			`)
		}
		if err == nil {
			var recentIDs []string
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err == nil {
					recentIDs = append(recentIDs, id)
				}
			}
			_ = rows.Close()
			for _, id := range recentIDs {
				if c := ensureCand(id); c != nil {
					c.bm25 = 0.5
					c.isSeedMatch = true
				}
			}
		}
	}

	// Rank top seeds before 1-2 hop graph expansion.
	seeds := make([]*candidate, 0, len(cands))
	for _, c := range cands {
		if c.isSeedMatch {
			seeds = append(seeds, c)
		}
	}
	sort.Slice(seeds, func(i, j int) bool {
		return seedScore(seeds[i].bm25, seeds[i].vector) > seedScore(seeds[j].bm25, seeds[j].vector)
	})
	if len(seeds) > 12 {
		seeds = seeds[:12]
	}

	// 3. 1–2 hop graph expansion from top seeds (strictly isolated within each seed's domain).
	for _, seed := range seeds {
		base := seedScore(seed.bm25, seed.vector)
		if base <= 0 {
			continue
		}
		seedDomain := seed.node.Namespace
		hop1 := s.adjacentNodesLocked(seed.node.ID, seedDomain, req.IncludeHistory, req.AtTime)
		for _, nb1 := range hop1 {
			c1 := ensureCand(nb1.targetID)
			if c1 == nil || c1.node.ID == seed.node.ID || c1.node.Namespace != seedDomain {
				continue
			}
			g1 := base * 0.55 * clampWeight(nb1.weight)
			if g1 > c1.graph {
				c1.graph = g1
				if !c1.isSeedMatch || c1.hopDepth == 0 {
					c1.hopDepth = 1
					c1.hopPath = []string{seed.node.Title, nb1.relation, c1.node.Title}
				}
			}

			// 2nd hop (strictly same domain)
			hop2 := s.adjacentNodesLocked(c1.node.ID, seedDomain, req.IncludeHistory, req.AtTime)
			for _, nb2 := range hop2 {
				c2 := ensureCand(nb2.targetID)
				if c2 == nil || c2.node.ID == seed.node.ID || c2.node.ID == c1.node.ID || c2.node.Namespace != seedDomain {
					continue
				}
				g2 := g1 * 0.45 * clampWeight(nb2.weight)
				if g2 > c2.graph {
					c2.graph = g2
					if !c2.isSeedMatch && (c2.hopDepth == 0 || c2.hopDepth > 2) {
						c2.hopDepth = 2
						c2.hopPath = []string{seed.node.Title, nb1.relation, c1.node.Title, nb2.relation, c2.node.Title}
					}
				}
			}
		}
	}

	// Assemble scored hits.
	allHits := make([]protocol.RecallHit, 0, len(cands))
	for _, c := range cands {
		final := 0.48*c.bm25 + 0.34*c.vector + 0.18*c.graph
		// Slightly prioritize user-verified facts over web scrapes / OCR when tied.
		if c.node.TrustLevel == protocol.TrustUserVerified {
			final *= 1.06
		}
		if c.node.ValidTo != nil {
			final *= 0.80 // historical / superseded penalty
		}
		var blobPtr *protocol.Blob
		if c.node.BlobHash != "" {
			if b, err := s.getBlobLocked(c.node.BlobHash); err == nil {
				bCopy := b
				blobPtr = &bCopy
			}
		}
		allHits = append(allHits, protocol.RecallHit{
			Node:        c.node,
			Blob:        blobPtr,
			BM25Score:   round4(c.bm25),
			VectorScore: round4(c.vector),
			GraphScore:  round4(c.graph),
			FinalScore:  round4(final),
			HopDepth:    c.hopDepth,
			HopPath:     c.hopPath,
			TokensUsed:  estimateTokens(c.node),
		})
	}

	sort.Slice(allHits, func(i, j int) bool {
		if allHits[i].FinalScore != allHits[j].FinalScore {
			return allHits[i].FinalScore > allHits[j].FinalScore
		}
		return allHits[i].Node.CreatedAt > allHits[j].Node.CreatedAt
	})

	// 4. Token-budget packing strictly honoring max_tokens.
	packed := make([]protocol.RecallHit, 0, len(allHits))
	totalTokens := 0
	truncated := false
	for _, h := range allHits {
		if totalTokens+h.TokensUsed > budget {
			if len(packed) == 0 && h.TokensUsed > budget {
				// Trim content of top hit so caller still gets the single best match within budget.
				maxChars := budget * 3
				if maxChars > 40 && len(h.Node.Content) > maxChars {
					h.Node.Content = h.Node.Content[:maxChars] + "…"
					h.TokensUsed = estimateTokens(h.Node)
				}
				packed = append(packed, h)
				totalTokens += h.TokensUsed
			}
			truncated = true
			break
		}
		packed = append(packed, h)
		totalTokens += h.TokensUsed
	}

	return protocol.RecallResponse{
		Query:        req.Query,
		Namespace:    req.Namespace,
		Hits:         packed,
		TotalTokens:  totalTokens,
		BudgetTokens: budget,
		Truncated:    truncated,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

// SearchDocs searches ingested documents & multimodal anchored chunks with optional media_types filtering.
func (s *Store) SearchDocs(ctx context.Context, req protocol.SearchDocsRequest) (protocol.SearchDocsResponse, error) {
	start := time.Now()
	budget := req.MaxTokens
	if budget <= 0 {
		budget = 2048
	}

	// Run hybrid recall with a generous internal budget, then filter to document/media blobs + media_types and repack.
	rec, err := s.Recall(ctx, protocol.RecallRequest{
		Query:     req.Query,
		Namespace: req.Namespace,
		MaxTokens: budget * 4,
	})
	if err != nil {
		return protocol.SearchDocsResponse{}, err
	}

	packed := make([]protocol.RecallHit, 0)
	totalTokens := 0
	truncated := false

	for _, h := range rec.Hits {
		if h.Node.Kind != protocol.KindDocument && h.Node.Kind != protocol.KindMedia && h.Node.BlobHash == "" {
			continue
		}
		if len(req.MediaTypes) > 0 && !matchesMediaTypes(h.Blob, req.MediaTypes) {
			continue
		}
		if totalTokens+h.TokensUsed > budget {
			truncated = true
			break
		}
		packed = append(packed, h)
		totalTokens += h.TokensUsed
	}

	return protocol.SearchDocsResponse{
		Query:        req.Query,
		Hits:         packed,
		TotalTokens:  totalTokens,
		BudgetTokens: budget,
		Truncated:    truncated,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

type neighbor struct {
	targetID string
	relation string
	weight   float64
}

func (s *Store) adjacentNodesLocked(nodeID, namespace string, includeHistory bool, atTime *int64) []neighbor {
	where := []string{"(from_node = ? OR to_node = ?)", "review_status = 'approved'"}
	args := []any{nodeID, nodeID}
	if namespace != "" {
		where = append(where, "namespace = ?")
		args = append(args, namespace)
	}
	if atTime != nil && *atTime > 0 {
		at := *atTime
		where = append(where, "valid_from <= ?")
		args = append(args, at)
		if !includeHistory {
			where = append(where, "(valid_to IS NULL OR valid_to > ?)")
			args = append(args, at)
		}
	} else if !includeHistory {
		where = append(where, "valid_to IS NULL")
	}

	rows, err := s.db.Query(fmt.Sprintf(`
		SELECT from_node, to_node, relation, weight FROM edges WHERE %s LIMIT 32
	`, strings.Join(where, " AND ")), args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []neighbor
	for rows.Next() {
		var fromID, toID, rel string
		var w float64
		if err := rows.Scan(&fromID, &toID, &rel, &w); err == nil {
			if fromID == nodeID {
				out = append(out, neighbor{targetID: toID, relation: rel, weight: w})
			} else {
				out = append(out, neighbor{targetID: fromID, relation: "←" + rel, weight: w})
			}
		}
	}
	return out
}

func nodeVisible(n protocol.Node, namespace string, includeHistory bool, atTime *int64) bool {
	if n.ReviewStatus != protocol.ReviewApproved {
		return false
	}
	if namespace != "" && n.Namespace != namespace {
		return false
	}
	if atTime != nil && *atTime > 0 {
		at := *atTime
		if n.ValidFrom > at {
			return false
		}
		if !includeHistory && n.ValidTo != nil && *n.ValidTo <= at {
			return false
		}
		return true
	}
	if !includeHistory && n.ValidTo != nil {
		return false
	}
	return true
}

func buildFTSQuery(q string) string {
	toks := tokenize(q)
	if len(toks) == 0 {
		return ""
	}
	// Quote every token and use OR with prefix matching so multi-word natural queries recall smoothly.
	parts := make([]string, 0, len(toks))
	seen := map[string]bool{}
	for _, t := range toks {
		if seen[t] {
			continue
		}
		seen[t] = true
		parts = append(parts, fmt.Sprintf(`"%s"*`, t))
		if len(parts) >= 12 {
			break
		}
	}
	return strings.Join(parts, " OR ")
}

func matchesMediaTypes(b *protocol.Blob, filters []string) bool {
	if b == nil {
		return false
	}
	mime := strings.ToLower(b.MimeType)
	for _, f := range filters {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		switch f {
		case "pdf":
			if strings.Contains(mime, "pdf") {
				return true
			}
		case "image", "images":
			if strings.HasPrefix(mime, "image/") {
				return true
			}
		case "audio":
			if strings.HasPrefix(mime, "audio/") {
				return true
			}
		case "video":
			if strings.HasPrefix(mime, "video/") {
				return true
			}
		case "spreadsheet", "spreadsheets", "csv", "xlsx":
			if strings.Contains(mime, "csv") || strings.Contains(mime, "spreadsheet") || strings.Contains(mime, "excel") {
				return true
			}
		case "text", "markdown", "md":
			if strings.HasPrefix(mime, "text/") {
				return true
			}
		default:
			if strings.HasPrefix(mime, f) || strings.Contains(mime, f) {
				return true
			}
		}
	}
	return false
}

func seedScore(bm25, vec float64) float64 {
	return 0.58*bm25 + 0.42*vec
}

func clampWeight(w float64) float64 {
	if w <= 0 {
		return 0.5
	}
	if w > 1.5 {
		return 1.5
	}
	return w
}

func estimateTokens(n protocol.Node) int {
	chars := len(n.Title) + len(n.Content) + len(n.Source) + 32
	return (chars + 3) / 4
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
