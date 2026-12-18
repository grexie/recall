package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/grexie/recall/pkg/protocol"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrNamespaceReadOnly = errors.New("domain is locked to read_only")
	ErrCrossDomain       = errors.New("operation cannot cross isolated memory domains")
)

// NormalizeDomainSlug enforces clean URL/MCP-safe domain slugs (lowercase letters, digits, hyphens).
func NormalizeDomainSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", fmt.Errorf("domain name is required")
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ':
			if b.Len() > 0 {
				b.WriteByte('-')
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}
	if len(slug) < 2 || len(slug) > 48 {
		return "", fmt.Errorf("domain name must be 2–48 alphanumeric/hyphen characters")
	}
	return slug, nil
}

// CreateDomain creates or updates a strictly isolated memory domain on sentinel.
func (s *Store) CreateDomain(req protocol.CreateDomainRequest) (protocol.DomainConfig, error) {
	slug, err := NormalizeDomainSlug(req.Name)
	if err != nil {
		return protocol.DomainConfig{}, err
	}
	display := strings.TrimSpace(req.DisplayName)
	if display == "" {
		display = strings.ToUpper(slug[:1]) + slug[1:]
	}
	color := strings.TrimSpace(req.Color)
	if color == "" {
		color = "#007AFF"
	}
	policy := req.Policy
	if policy == "" {
		policy = protocol.PolicyOpen
	}
	switch policy {
	case protocol.PolicyOpen, protocol.PolicyReadOnly, protocol.PolicyWriteRequiresReview:
	default:
		return protocol.DomainConfig{}, fmt.Errorf("invalid policy %q", policy)
	}

	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO namespace_policies(namespace, display_name, description, color, policy, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(namespace) DO UPDATE SET
			display_name = CASE WHEN excluded.display_name != '' THEN excluded.display_name ELSE namespace_policies.display_name END,
			description = CASE WHEN excluded.description != '' THEN excluded.description ELSE namespace_policies.description END,
			color = CASE WHEN excluded.color != '' THEN excluded.color ELSE namespace_policies.color END,
			policy = excluded.policy,
			updated_at = excluded.updated_at
	`, slug, display, strings.TrimSpace(req.Description), color, policy, now, now)
	if err != nil {
		return protocol.DomainConfig{}, err
	}
	return protocol.DomainConfig{
		Name:        slug,
		DisplayName: display,
		Description: strings.TrimSpace(req.Description),
		Color:       color,
		Policy:      policy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

// ListDomains returns all strictly isolated memory domains with their counts and metadata.
func (s *Store) ListDomains() ([]protocol.DomainConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.db.Query(`
		SELECT ns.namespace,
		       COALESCE(NULLIF(p.display_name,''), ns.namespace),
		       COALESCE(p.description, ''),
		       COALESCE(NULLIF(p.color,''), '#007AFF'),
		       COALESCE(p.policy, 'open'),
		       (SELECT COUNT(*) FROM nodes n WHERE n.namespace = ns.namespace AND n.valid_to IS NULL AND n.review_status = 'approved'),
		       (SELECT COUNT(*) FROM edges e WHERE e.namespace = ns.namespace AND e.valid_to IS NULL AND e.review_status = 'approved'),
		       (SELECT COUNT(*) FROM blobs b WHERE b.namespace = ns.namespace),
		       COALESCE(p.created_at, 0),
		       COALESCE(p.updated_at, 0)
		FROM (
			SELECT namespace FROM namespace_policies
			UNION
			SELECT DISTINCT namespace FROM nodes
		) ns
		LEFT JOIN namespace_policies p ON p.namespace = ns.namespace
		ORDER BY ns.namespace ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.DomainConfig, 0)
	for rows.Next() {
		var d protocol.DomainConfig
		if err := rows.Scan(&d.Name, &d.DisplayName, &d.Description, &d.Color, &d.Policy, &d.NodeCount, &d.EdgeCount, &d.BlobCount, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) getNamespacePolicyLocked(ns string) string {
	var policy string
	err := s.db.QueryRow(`SELECT policy FROM namespace_policies WHERE namespace = ?`, ns).Scan(&policy)
	if err != nil || policy == "" {
		return protocol.PolicyOpen
	}
	return policy
}

// SetNamespacePolicy sets open, read_only, or write_requires_review on a namespace.
func (s *Store) SetNamespacePolicy(namespace, policy string) (protocol.NamespacePolicyConfig, error) {
	if namespace == "" {
		return protocol.NamespacePolicyConfig{}, fmt.Errorf("namespace required")
	}
	switch policy {
	case protocol.PolicyOpen, protocol.PolicyReadOnly, protocol.PolicyWriteRequiresReview:
	default:
		return protocol.NamespacePolicyConfig{}, fmt.Errorf("invalid policy %q", policy)
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO namespace_policies(namespace, policy, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(namespace) DO UPDATE SET policy = excluded.policy, updated_at = excluded.updated_at`,
		namespace, policy, now,
	)
	if err != nil {
		return protocol.NamespacePolicyConfig{}, err
	}
	return protocol.NamespacePolicyConfig{Namespace: namespace, Policy: policy, UpdatedAt: now}, nil
}

// ListNamespaces lists all known namespaces with their moderation policy and active node counts.
func (s *Store) ListNamespaces() ([]protocol.NamespacePolicyConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listNamespacesLocked()
}

func (s *Store) listNamespacesLocked() ([]protocol.NamespacePolicyConfig, error) {
	rows, err := s.db.Query(`
		SELECT ns.namespace,
		       COALESCE(NULLIF(p.display_name,''), ns.namespace),
		       COALESCE(p.description, ''),
		       COALESCE(NULLIF(p.color,''), '#007AFF'),
		       COALESCE(p.policy, 'open'),
		       COALESCE(p.updated_at, 0),
		       (SELECT COUNT(*) FROM nodes n WHERE n.namespace = ns.namespace AND n.valid_to IS NULL AND n.review_status = 'approved')
		FROM (
			SELECT namespace FROM namespace_policies
			UNION
			SELECT DISTINCT namespace FROM nodes
		) ns
		LEFT JOIN namespace_policies p ON p.namespace = ns.namespace
		ORDER BY ns.namespace ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.NamespacePolicyConfig, 0)
	for rows.Next() {
		var cfg protocol.NamespacePolicyConfig
		if err := rows.Scan(&cfg.Namespace, &cfg.DisplayName, &cfg.Description, &cfg.Color, &cfg.Policy, &cfg.UpdatedAt, &cfg.NodeCount); err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}

// Remember stores a memory/fact node, extracts/links entity nodes, handles superseding, and respects idempotency & review policies.
func (s *Store) Remember(ctx context.Context, req protocol.RememberRequest) (protocol.RememberResponse, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return protocol.RememberResponse{}, fmt.Errorf("text is required")
	}
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" {
		ns = "personal"
	}
	kind := req.Kind
	if kind == "" {
		kind = protocol.KindMemory
	}
	trust := req.TrustLevel
	if trust == "" {
		if req.AgentScoped {
			trust = protocol.TrustAgentInferred
		} else {
			trust = protocol.TrustUserVerified
		}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = deriveTitle(text)
	}
	now := time.Now().Unix()
	validFrom := now
	if req.ValidFrom != nil && *req.ValidFrom > 0 {
		validFrom = *req.ValidFrom
	}

	vec, _ := s.embedder.Embed(ctx, title+" "+text)

	s.mu.Lock()
	defer s.mu.Unlock()

	// Idempotency check (Codex Section 5).
	if req.IdempotencyKey != "" {
		var existingID string
		err := s.db.QueryRow(`SELECT result_id FROM idempotency_keys WHERE key = ? AND kind = 'remember'`, req.IdempotencyKey).Scan(&existingID)
		if err == nil && existingID != "" {
			if node, nerr := s.getNodeLocked(existingID); nerr == nil {
				return protocol.RememberResponse{
					Node:          node,
					Deduplicated:  true,
					PendingReview: node.ReviewStatus == protocol.ReviewPending,
				}, nil
			}
		}
	}

	reviewStatus := protocol.ReviewApproved
	if req.AgentScoped {
		policy := s.getNamespacePolicyLocked(ns)
		switch policy {
		case protocol.PolicyReadOnly:
			return protocol.RememberResponse{}, ErrNamespaceReadOnly
		case protocol.PolicyWriteRequiresReview:
			reviewStatus = protocol.ReviewPending
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.RememberResponse{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, _ = tx.Exec(`INSERT OR IGNORE INTO namespace_policies(namespace, policy, updated_at) VALUES(?, ?, ?)`, ns, protocol.PolicyOpen, now)

	nodeID := "mem_" + uuid.New().String()[:12]
	node := protocol.Node{
		ID:           nodeID,
		Namespace:    ns,
		Kind:         kind,
		Title:        title,
		Content:      text,
		TrustLevel:   trust,
		Source:       req.Source,
		ValidFrom:    validFrom,
		ReviewStatus: reviewStatus,
		CreatedAt:    now,
	}

	_, err = tx.Exec(`
		INSERT INTO nodes(id, namespace, kind, title, content, blob_hash, anchor_json, trust_level, source, valid_from, valid_to, superseded_by, review_status, created_at)
		VALUES(?, ?, ?, ?, ?, NULL, NULL, ?, ?, ?, NULL, NULL, ?, ?)
	`, node.ID, node.Namespace, node.Kind, node.Title, node.Content, node.TrustLevel, node.Source, node.ValidFrom, node.ReviewStatus, node.CreatedAt)
	if err != nil {
		return protocol.RememberResponse{}, fmt.Errorf("insert node: %w", err)
	}

	if reviewStatus == protocol.ReviewApproved {
		if err := indexNodeTx(tx, node, vec, s.embedder.ModelName(), now); err != nil {
			return protocol.RememberResponse{}, err
		}
	}

	var entityNodes []protocol.Node
	var edges []protocol.Edge

	// Link entities (deduplicated per namespace by lower-cased title).
	seenEnt := map[string]bool{}
	for _, rawEnt := range req.Entities {
		name := strings.TrimSpace(rawEnt)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seenEnt[key] {
			continue
		}
		seenEnt[key] = true

		entNode, err := s.findOrCreateEntityTx(ctx, tx, ns, name, trust, req.Source, reviewStatus, validFrom, now)
		if err != nil {
			return protocol.RememberResponse{}, err
		}
		entityNodes = append(entityNodes, entNode)

		edge := protocol.Edge{
			ID:           "edg_" + uuid.New().String()[:12],
			Namespace:    ns,
			FromNode:     node.ID,
			ToNode:       entNode.ID,
			Relation:     "mentions",
			Weight:       1.0,
			ValidFrom:    validFrom,
			ReviewStatus: reviewStatus,
			CreatedAt:    now,
		}
		if _, err := tx.Exec(`
			INSERT INTO edges(id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)
		`, edge.ID, edge.Namespace, edge.FromNode, edge.ToNode, edge.Relation, edge.Weight, edge.ValidFrom, edge.ReviewStatus, edge.CreatedAt); err != nil {
			return protocol.RememberResponse{}, err
		}
		edges = append(edges, edge)
	}

	// Handle superseding an older fact/decision without losing temporal audit history (strictly within same domain).
	if req.SupersedesID != "" && reviewStatus == protocol.ReviewApproved {
		var oldNS string
		if err := tx.QueryRow(`SELECT namespace FROM nodes WHERE id = ?`, req.SupersedesID).Scan(&oldNS); err == nil && oldNS != ns {
			return protocol.RememberResponse{}, ErrCrossDomain
		}
		_, err := tx.Exec(`UPDATE nodes SET valid_to = ?, superseded_by = ? WHERE id = ? AND namespace = ?`, validFrom, node.ID, req.SupersedesID, ns)
		if err != nil {
			return protocol.RememberResponse{}, fmt.Errorf("supersede old node: %w", err)
		}
		edge := protocol.Edge{
			ID:           "edg_" + uuid.New().String()[:12],
			Namespace:    ns,
			FromNode:     node.ID,
			ToNode:       req.SupersedesID,
			Relation:     "supersedes",
			Weight:       1.0,
			ValidFrom:    validFrom,
			ReviewStatus: protocol.ReviewApproved,
			CreatedAt:    now,
		}
		_, _ = tx.Exec(`
			INSERT INTO edges(id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)
		`, edge.ID, edge.Namespace, edge.FromNode, edge.ToNode, edge.Relation, edge.Weight, edge.ValidFrom, edge.ReviewStatus, edge.CreatedAt)
		edges = append(edges, edge)
	}

	if req.IdempotencyKey != "" {
		_, _ = tx.Exec(`INSERT OR IGNORE INTO idempotency_keys(key, kind, result_id, created_at) VALUES(?, 'remember', ?, ?)`,
			req.IdempotencyKey, node.ID, now)
	}

	if err := tx.Commit(); err != nil {
		return protocol.RememberResponse{}, err
	}

	return protocol.RememberResponse{
		Node:          node,
		EntityNodes:   entityNodes,
		Edges:         edges,
		PendingReview: reviewStatus == protocol.ReviewPending,
	}, nil
}

func (s *Store) findOrCreateEntityTx(ctx context.Context, tx *sql.Tx, ns, name, trust, source, reviewStatus string, validFrom, now int64) (protocol.Node, error) {
	var n protocol.Node
	err := tx.QueryRow(`
		SELECT id, namespace, kind, title, content, trust_level, source, valid_from, valid_to, COALESCE(superseded_by,''), review_status, created_at
		FROM nodes
		WHERE namespace = ? AND kind = 'entity' AND lower(title) = lower(?) AND valid_to IS NULL
		LIMIT 1
	`, ns, name).Scan(&n.ID, &n.Namespace, &n.Kind, &n.Title, &n.Content, &n.TrustLevel, &n.Source, &n.ValidFrom, &n.ValidTo, &n.SupersededBy, &n.ReviewStatus, &n.CreatedAt)
	if err == nil {
		return n, nil
	}

	ent := protocol.Node{
		ID:           "ent_" + uuid.New().String()[:12],
		Namespace:    ns,
		Kind:         protocol.KindEntity,
		Title:        name,
		Content:      name,
		TrustLevel:   trust,
		Source:       source,
		ValidFrom:    validFrom,
		ReviewStatus: reviewStatus,
		CreatedAt:    now,
	}
	_, err = tx.Exec(`
		INSERT INTO nodes(id, namespace, kind, title, content, blob_hash, anchor_json, trust_level, source, valid_from, valid_to, superseded_by, review_status, created_at)
		VALUES(?, ?, ?, ?, ?, NULL, NULL, ?, ?, ?, NULL, NULL, ?, ?)
	`, ent.ID, ent.Namespace, ent.Kind, ent.Title, ent.Content, ent.TrustLevel, ent.Source, ent.ValidFrom, ent.ReviewStatus, ent.CreatedAt)
	if err != nil {
		return protocol.Node{}, err
	}
	if reviewStatus == protocol.ReviewApproved {
		vec, _ := s.embedder.Embed(ctx, ent.Title)
		if err := indexNodeTx(tx, ent, vec, s.embedder.ModelName(), now); err != nil {
			return protocol.Node{}, err
		}
	}
	return ent, nil
}

// InsertIngestedNode stores an extracted multimodal document/media chunk node with its anchor and blob reference.
func (s *Store) InsertIngestedNode(ctx context.Context, node protocol.Node, parentNodeID string) (protocol.Node, error) {
	now := time.Now().Unix()
	if node.ID == "" {
		node.ID = "doc_" + uuid.New().String()[:12]
	}
	if node.Namespace == "" {
		node.Namespace = "personal"
	}
	if node.TrustLevel == "" {
		node.TrustLevel = protocol.TrustBlobOCR
	}
	if node.ValidFrom == 0 {
		node.ValidFrom = now
	}
	if node.CreatedAt == 0 {
		node.CreatedAt = now
	}
	if node.ReviewStatus == "" {
		node.ReviewStatus = protocol.ReviewApproved
	}

	var anchorJSON sql.NullString
	if node.Anchor != nil {
		raw, err := json.Marshal(node.Anchor)
		if err != nil {
			return protocol.Node{}, err
		}
		anchorJSON = sql.NullString{String: string(raw), Valid: true}
	}
	var blobHash sql.NullString
	if node.BlobHash != "" {
		blobHash = sql.NullString{String: node.BlobHash, Valid: true}
	}

	vec, _ := s.embedder.Embed(ctx, node.Title+" "+node.Content)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.Node{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, _ = tx.Exec(`INSERT OR IGNORE INTO namespace_policies(namespace, policy, updated_at) VALUES(?, ?, ?)`, node.Namespace, protocol.PolicyOpen, now)

	_, err = tx.Exec(`
		INSERT INTO nodes(id, namespace, kind, title, content, blob_hash, anchor_json, trust_level, source, valid_from, valid_to, superseded_by, review_status, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, ?, ?)
	`, node.ID, node.Namespace, node.Kind, node.Title, node.Content, blobHash, anchorJSON, node.TrustLevel, node.Source, node.ValidFrom, node.ReviewStatus, node.CreatedAt)
	if err != nil {
		return protocol.Node{}, err
	}

	if err := indexNodeTx(tx, node, vec, s.embedder.ModelName(), now); err != nil {
		return protocol.Node{}, err
	}

	if parentNodeID != "" {
		edgeID := "edg_" + uuid.New().String()[:12]
		_, err = tx.Exec(`
			INSERT INTO edges(id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at)
			VALUES(?, ?, ?, ?, 'chunk_of', 0.9, ?, NULL, 'approved', ?)
		`, edgeID, node.Namespace, node.ID, parentNodeID, node.ValidFrom, now)
		if err != nil {
			return protocol.Node{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return protocol.Node{}, err
	}
	return node, nil
}

// Link creates or supersedes an explicit graph edge between two nodes.
func (s *Store) Link(req protocol.LinkRequest) (protocol.LinkResponse, error) {
	if req.FromID == "" || req.ToID == "" || strings.TrimSpace(req.Relation) == "" {
		return protocol.LinkResponse{}, fmt.Errorf("from_id, to_id, and relation are required")
	}
	now := time.Now().Unix()
	validFrom := now
	if req.ValidFrom != nil && *req.ValidFrom > 0 {
		validFrom = *req.ValidFrom
	}
	weight := req.Weight
	if weight <= 0 {
		weight = 1.0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fromNode, err := s.getNodeLocked(req.FromID)
	if err != nil {
		return protocol.LinkResponse{}, fmt.Errorf("from_id not found: %w", err)
	}
	toNode, err := s.getNodeLocked(req.ToID)
	if err != nil {
		return protocol.LinkResponse{}, fmt.Errorf("to_id not found: %w", err)
	}
	// Strict per-domain memory isolation: edges cannot cross domains.
	if fromNode.Namespace != toNode.Namespace {
		return protocol.LinkResponse{}, ErrCrossDomain
	}

	ns := req.Namespace
	if ns == "" {
		ns = fromNode.Namespace
	} else if ns != fromNode.Namespace {
		return protocol.LinkResponse{}, ErrCrossDomain
	}

	reviewStatus := protocol.ReviewApproved
	if req.AgentScoped {
		policy := s.getNamespacePolicyLocked(ns)
		switch policy {
		case protocol.PolicyReadOnly:
			return protocol.LinkResponse{}, ErrNamespaceReadOnly
		case protocol.PolicyWriteRequiresReview:
			reviewStatus = protocol.ReviewPending
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.LinkResponse{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if req.SupersedesEdgeID != "" && reviewStatus == protocol.ReviewApproved {
		_, err = tx.Exec(`UPDATE edges SET valid_to = ? WHERE id = ?`, validFrom, req.SupersedesEdgeID)
		if err != nil {
			return protocol.LinkResponse{}, err
		}
	}

	edge := protocol.Edge{
		ID:           "edg_" + uuid.New().String()[:12],
		Namespace:    ns,
		FromNode:     req.FromID,
		ToNode:       req.ToID,
		Relation:     strings.TrimSpace(req.Relation),
		Weight:       weight,
		ValidFrom:    validFrom,
		ReviewStatus: reviewStatus,
		CreatedAt:    now,
	}
	_, err = tx.Exec(`
		INSERT INTO edges(id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)
	`, edge.ID, edge.Namespace, edge.FromNode, edge.ToNode, edge.Relation, edge.Weight, edge.ValidFrom, edge.ReviewStatus, edge.CreatedAt)
	if err != nil {
		return protocol.LinkResponse{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.LinkResponse{}, err
	}
	return protocol.LinkResponse{
		Edge:          edge,
		PendingReview: reviewStatus == protocol.ReviewPending,
	}, nil
}

// Forget soft-deletes (sets valid_to) or hard-deletes a node or edge.
func (s *Store) Forget(req protocol.ForgetRequest) (protocol.ForgetResponse, error) {
	if req.ID == "" {
		return protocol.ForgetResponse{}, fmt.Errorf("id is required")
	}
	now := time.Now().Unix()

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.ForgetResponse{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var nodeNS string
	if err := tx.QueryRow(`SELECT namespace FROM nodes WHERE id = ?`, req.ID).Scan(&nodeNS); err == nil {
		if req.Namespace != "" && nodeNS != req.Namespace {
			return protocol.ForgetResponse{}, ErrCrossDomain
		}
		if req.HardDelete {
			_, _ = tx.Exec(`DELETE FROM nodes_fts WHERE node_id = ?`, req.ID)
			_, _ = tx.Exec(`DELETE FROM node_vectors WHERE node_id = ?`, req.ID)
			_, _ = tx.Exec(`DELETE FROM edges WHERE from_node = ? OR to_node = ?`, req.ID, req.ID)
			_, err = tx.Exec(`DELETE FROM nodes WHERE id = ?`, req.ID)
		} else {
			_, err = tx.Exec(`UPDATE nodes SET valid_to = ? WHERE id = ?`, now, req.ID)
			_, _ = tx.Exec(`UPDATE edges SET valid_to = ? WHERE (from_node = ? OR to_node = ?) AND valid_to IS NULL`, now, req.ID, req.ID)
		}
		if err != nil {
			return protocol.ForgetResponse{}, err
		}
		if err := tx.Commit(); err != nil {
			return protocol.ForgetResponse{}, err
		}
		return protocol.ForgetResponse{ID: req.ID, Kind: "node", HardDelete: req.HardDelete, ValidTo: now}, nil
	}

	var edgeNS string
	if err := tx.QueryRow(`SELECT namespace FROM edges WHERE id = ?`, req.ID).Scan(&edgeNS); err == nil {
		if req.Namespace != "" && edgeNS != req.Namespace {
			return protocol.ForgetResponse{}, ErrCrossDomain
		}
		if req.HardDelete {
			_, err = tx.Exec(`DELETE FROM edges WHERE id = ?`, req.ID)
		} else {
			_, err = tx.Exec(`UPDATE edges SET valid_to = ? WHERE id = ?`, now, req.ID)
		}
		if err != nil {
			return protocol.ForgetResponse{}, err
		}
		if err := tx.Commit(); err != nil {
			return protocol.ForgetResponse{}, err
		}
		return protocol.ForgetResponse{ID: req.ID, Kind: "edge", HardDelete: req.HardDelete, ValidTo: now}, nil
	}

	return protocol.ForgetResponse{}, ErrNotFound
}

// UpdateNode edits a node inline from the Web Memory Studio and reindexes FTS5 + vectors.
func (s *Store) UpdateNode(ctx context.Context, req protocol.UpdateNodeRequest) (protocol.Node, error) {
	if req.ID == "" {
		return protocol.Node{}, fmt.Errorf("id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.getNodeLocked(req.ID)
	if err != nil {
		return protocol.Node{}, err
	}
	if req.Title != nil {
		node.Title = *req.Title
	}
	if req.Content != nil {
		node.Content = *req.Content
	}
	if req.Kind != nil && *req.Kind != "" {
		node.Kind = *req.Kind
	}
	if req.Namespace != nil && *req.Namespace != "" {
		node.Namespace = *req.Namespace
	}
	if req.TrustLevel != nil && *req.TrustLevel != "" {
		node.TrustLevel = *req.TrustLevel
	}
	if req.Source != nil {
		node.Source = *req.Source
	}

	vec, _ := s.embedder.Embed(ctx, node.Title+" "+node.Content)
	now := time.Now().Unix()

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.Node{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		UPDATE nodes SET title = ?, content = ?, kind = ?, namespace = ?, trust_level = ?, source = ? WHERE id = ?
	`, node.Title, node.Content, node.Kind, node.Namespace, node.TrustLevel, node.Source, node.ID)
	if err != nil {
		return protocol.Node{}, err
	}

	if node.ReviewStatus == protocol.ReviewApproved {
		if err := indexNodeTx(tx, node, vec, s.embedder.ModelName(), now); err != nil {
			return protocol.Node{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return protocol.Node{}, err
	}
	return node, nil
}

// SupersedeNode marks oldID as superseded_by newID and links them temporally.
func (s *Store) SupersedeNode(oldID, newID string) (protocol.Edge, error) {
	if oldID == "" || newID == "" || oldID == newID {
		return protocol.Edge{}, fmt.Errorf("distinct old_id and new_id are required")
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()

	oldNode, err := s.getNodeLocked(oldID)
	if err != nil {
		return protocol.Edge{}, fmt.Errorf("old_id: %w", err)
	}
	newNode, err := s.getNodeLocked(newID)
	if err != nil {
		return protocol.Edge{}, fmt.Errorf("new_id: %w", err)
	}
	if oldNode.Namespace != newNode.Namespace {
		return protocol.Edge{}, ErrCrossDomain
	}

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.Edge{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`UPDATE nodes SET valid_to = ?, superseded_by = ? WHERE id = ?`, now, newNode.ID, oldNode.ID); err != nil {
		return protocol.Edge{}, err
	}
	edge := protocol.Edge{
		ID:           "edg_" + uuid.New().String()[:12],
		Namespace:    newNode.Namespace,
		FromNode:     newNode.ID,
		ToNode:       oldNode.ID,
		Relation:     "supersedes",
		Weight:       1.0,
		ValidFrom:    now,
		ReviewStatus: protocol.ReviewApproved,
		CreatedAt:    now,
	}
	_, err = tx.Exec(`
		INSERT INTO edges(id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, NULL, 'approved', ?)
	`, edge.ID, edge.Namespace, edge.FromNode, edge.ToNode, edge.Relation, edge.Weight, edge.ValidFrom, edge.CreatedAt)
	if err != nil {
		return protocol.Edge{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.Edge{}, err
	}
	return edge, nil
}

// MergeNodes merges sourceID into targetID, appending distinct content, rewiring edges, and superseding sourceID.
func (s *Store) MergeNodes(ctx context.Context, sourceID, targetID string) (protocol.Node, error) {
	if sourceID == "" || targetID == "" || sourceID == targetID {
		return protocol.Node{}, fmt.Errorf("distinct source_id and target_id are required")
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()

	src, err := s.getNodeLocked(sourceID)
	if err != nil {
		return protocol.Node{}, fmt.Errorf("source_id: %w", err)
	}
	dst, err := s.getNodeLocked(targetID)
	if err != nil {
		return protocol.Node{}, fmt.Errorf("target_id: %w", err)
	}
	if src.Namespace != dst.Namespace {
		return protocol.Node{}, ErrCrossDomain
	}

	if src.Content != "" && !strings.Contains(dst.Content, src.Content) {
		if dst.Content != "" {
			dst.Content += "\n\n" + src.Content
		} else {
			dst.Content = src.Content
		}
	}
	vec, _ := s.embedder.Embed(ctx, dst.Title+" "+dst.Content)

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.Node{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`UPDATE nodes SET content = ? WHERE id = ?`, dst.Content, dst.ID); err != nil {
		return protocol.Node{}, err
	}
	if err := indexNodeTx(tx, dst, vec, s.embedder.ModelName(), now); err != nil {
		return protocol.Node{}, err
	}
	// Rewire active edges from source to target (avoiding self-loops).
	_, _ = tx.Exec(`UPDATE edges SET from_node = ? WHERE from_node = ? AND to_node != ? AND valid_to IS NULL`, dst.ID, src.ID, dst.ID)
	_, _ = tx.Exec(`UPDATE edges SET to_node = ? WHERE to_node = ? AND from_node != ? AND valid_to IS NULL`, dst.ID, src.ID, dst.ID)
	// Mark source superseded by target.
	_, err = tx.Exec(`UPDATE nodes SET valid_to = ?, superseded_by = ? WHERE id = ?`, now, dst.ID, src.ID)
	if err != nil {
		return protocol.Node{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.Node{}, err
	}
	return dst, nil
}

// ListReviewQueue returns pending nodes and edges awaiting user approval.
func (s *Store) ListReviewQueue() (protocol.ReviewQueueResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nodeRows, err := s.db.Query(`
		SELECT id, namespace, kind, title, content, COALESCE(blob_hash,''), COALESCE(anchor_json,''), trust_level, source, valid_from, valid_to, COALESCE(superseded_by,''), review_status, created_at
		FROM nodes WHERE review_status = 'pending' ORDER BY created_at DESC LIMIT 200
	`)
	if err != nil {
		return protocol.ReviewQueueResponse{}, err
	}
	defer nodeRows.Close()

	nodes := make([]protocol.Node, 0)
	for nodeRows.Next() {
		n, err := scanNode(nodeRows)
		if err != nil {
			_ = nodeRows.Close()
			return protocol.ReviewQueueResponse{}, err
		}
		nodes = append(nodes, n)
	}
	_ = nodeRows.Close()

	edgeRows, err := s.db.Query(`
		SELECT id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at
		FROM edges WHERE review_status = 'pending' ORDER BY created_at DESC LIMIT 200
	`)
	if err != nil {
		return protocol.ReviewQueueResponse{}, err
	}
	defer edgeRows.Close()

	edges := make([]protocol.Edge, 0)
	for edgeRows.Next() {
		var e protocol.Edge
		if err := edgeRows.Scan(&e.ID, &e.Namespace, &e.FromNode, &e.ToNode, &e.Relation, &e.Weight, &e.ValidFrom, &e.ValidTo, &e.ReviewStatus, &e.CreatedAt); err != nil {
			return protocol.ReviewQueueResponse{}, err
		}
		edges = append(edges, e)
	}

	return protocol.ReviewQueueResponse{Nodes: nodes, Edges: edges}, nil
}

// DecideReview approves or rejects a pending node or edge.
func (s *Store) DecideReview(ctx context.Context, req protocol.ReviewDecisionRequest) error {
	now := time.Now().Unix()
	status := protocol.ReviewRejected
	if req.Approve {
		status = protocol.ReviewApproved
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var pendingNode protocol.Node
	if req.ItemType == "node" {
		var err error
		pendingNode, err = s.getNodeLocked(req.ID)
		if err != nil {
			return err
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	switch req.ItemType {
	case "node":
		node := pendingNode
		if req.Approve {
			if _, err := tx.Exec(`UPDATE nodes SET review_status = 'approved', trust_level = ? WHERE id = ?`, protocol.TrustUserVerified, req.ID); err != nil {
				return err
			}
			// Also approve pending edges connected to this node whose other endpoint is approved.
			_, _ = tx.Exec(`UPDATE edges SET review_status = 'approved' WHERE (from_node = ? OR to_node = ?) AND review_status = 'pending'`, req.ID, req.ID)
			node.ReviewStatus = protocol.ReviewApproved
			node.TrustLevel = protocol.TrustUserVerified
			vec, _ := s.embedder.Embed(ctx, node.Title+" "+node.Content)
			if err := indexNodeTx(tx, node, vec, s.embedder.ModelName(), now); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(`UPDATE nodes SET review_status = 'rejected', valid_to = ? WHERE id = ?`, now, req.ID); err != nil {
				return err
			}
			_, _ = tx.Exec(`UPDATE edges SET review_status = 'rejected', valid_to = ? WHERE from_node = ? OR to_node = ?`, now, req.ID, req.ID)
		}
	case "edge":
		if req.Approve {
			_, err = tx.Exec(`UPDATE edges SET review_status = ? WHERE id = ?`, status, req.ID)
		} else {
			_, err = tx.Exec(`UPDATE edges SET review_status = ?, valid_to = ? WHERE id = ?`, status, now, req.ID)
		}
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown item_type %q", req.ItemType)
	}

	return tx.Commit()
}

// GraphSnapshot returns nodes & edges filtered by namespace, kind, trust_level, and temporal timestamp (time-travel).
func (s *Store) GraphSnapshot(req protocol.GraphSnapshotRequest) (protocol.GraphSnapshotResponse, error) {
	limit := req.Limit
	if limit <= 0 || limit > 1000 {
		limit = 400
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var minT, maxT sql.NullInt64
	_ = s.db.QueryRow(`SELECT MIN(valid_from), MAX(COALESCE(valid_to, valid_from)) FROM nodes WHERE review_status = 'approved'`).Scan(&minT, &maxT)
	now := time.Now().Unix()
	minTime := now - 86400
	maxTime := now
	if minT.Valid {
		minTime = minT.Int64
	}
	if maxT.Valid && maxT.Int64 > maxTime {
		maxTime = maxT.Int64
	}

	where := []string{"review_status = 'approved'"}
	args := []any{}
	if req.Namespace != "" {
		where = append(where, "namespace = ?")
		args = append(args, req.Namespace)
	}
	if len(req.Kinds) > 0 {
		ph := make([]string, len(req.Kinds))
		for i, k := range req.Kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		where = append(where, "kind IN ("+strings.Join(ph, ",")+")")
	}
	if len(req.TrustLevels) > 0 {
		ph := make([]string, len(req.TrustLevels))
		for i, t := range req.TrustLevels {
			ph[i] = "?"
			args = append(args, t)
		}
		where = append(where, "trust_level IN ("+strings.Join(ph, ",")+")")
	}
	if req.AtTime != nil && *req.AtTime > 0 {
		at := *req.AtTime
		where = append(where, "valid_from <= ?")
		args = append(args, at)
		if !req.IncludeSuperseded {
			where = append(where, "(valid_to IS NULL OR valid_to > ?)")
			args = append(args, at)
		}
	} else if !req.IncludeSuperseded {
		where = append(where, "valid_to IS NULL")
	}

	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT id, namespace, kind, title, content, COALESCE(blob_hash,''), COALESCE(anchor_json,''), trust_level, source, valid_from, valid_to, COALESCE(superseded_by,''), review_status, created_at
		FROM nodes
		WHERE %s
		ORDER BY created_at DESC
		LIMIT ?
	`, strings.Join(where, " AND "))

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return protocol.GraphSnapshotResponse{}, err
	}
	defer rows.Close()

	nodes := make([]protocol.Node, 0)
	nodeSet := make(map[string]bool)
	blobHashes := make(map[string]bool)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			_ = rows.Close()
			return protocol.GraphSnapshotResponse{}, err
		}
		nodes = append(nodes, n)
		nodeSet[n.ID] = true
		if n.BlobHash != "" {
			blobHashes[n.BlobHash] = true
		}
	}
	_ = rows.Close()

	// Fetch edges connecting included nodes.
	edgeWhere := []string{"review_status = 'approved'"}
	edgeArgs := []any{}
	if req.Namespace != "" {
		edgeWhere = append(edgeWhere, "namespace = ?")
		edgeArgs = append(edgeArgs, req.Namespace)
	}
	if req.AtTime != nil && *req.AtTime > 0 {
		at := *req.AtTime
		edgeWhere = append(edgeWhere, "valid_from <= ?")
		edgeArgs = append(edgeArgs, at)
		if !req.IncludeSuperseded {
			edgeWhere = append(edgeWhere, "(valid_to IS NULL OR valid_to > ?)")
			edgeArgs = append(edgeArgs, at)
		}
	} else if !req.IncludeSuperseded {
		edgeWhere = append(edgeWhere, "valid_to IS NULL")
	}

	edgeRows, err := s.db.Query(fmt.Sprintf(`
		SELECT id, namespace, from_node, to_node, relation, weight, valid_from, valid_to, review_status, created_at
		FROM edges WHERE %s ORDER BY created_at DESC LIMIT 2000
	`, strings.Join(edgeWhere, " AND ")), edgeArgs...)
	if err != nil {
		return protocol.GraphSnapshotResponse{}, err
	}
	defer edgeRows.Close()

	edges := make([]protocol.Edge, 0)
	for edgeRows.Next() {
		var e protocol.Edge
		if err := edgeRows.Scan(&e.ID, &e.Namespace, &e.FromNode, &e.ToNode, &e.Relation, &e.Weight, &e.ValidFrom, &e.ValidTo, &e.ReviewStatus, &e.CreatedAt); err != nil {
			_ = edgeRows.Close()
			return protocol.GraphSnapshotResponse{}, err
		}
		if nodeSet[e.FromNode] && nodeSet[e.ToNode] {
			edges = append(edges, e)
		}
	}
	_ = edgeRows.Close()

	blobs := make(map[string]protocol.Blob, len(blobHashes))
	for h := range blobHashes {
		if b, err := s.getBlobLocked(h); err == nil {
			blobs[h] = b
		}
	}

	namespaces, _ := s.listNamespacesLocked()

	return protocol.GraphSnapshotResponse{
		Nodes:      nodes,
		Edges:      edges,
		Blobs:      blobs,
		Namespaces: namespaces,
		MinTime:    minTime,
		MaxTime:    maxTime,
	}, nil
}

// GetNode fetches a single node by ID.
func (s *Store) GetNode(id string) (protocol.Node, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getNodeLocked(id)
}

func (s *Store) getNodeLocked(id string) (protocol.Node, error) {
	row := s.db.QueryRow(`
		SELECT id, namespace, kind, title, content, COALESCE(blob_hash,''), COALESCE(anchor_json,''), trust_level, source, valid_from, valid_to, COALESCE(superseded_by,''), review_status, created_at
		FROM nodes WHERE id = ?
	`, id)
	return scanNode(row)
}

// Stats computes live storage metrics for sentinel.
func (s *Store) Stats() (nodeCount, edgeCount, blobCount int, blobBytes int64, pendingReviews, queuedJobs int, namespaces []protocol.NamespacePolicyConfig) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE valid_to IS NULL AND review_status = 'approved'`).Scan(&nodeCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM edges WHERE valid_to IS NULL AND review_status = 'approved'`).Scan(&edgeCount)
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM blobs`).Scan(&blobCount, &blobBytes)
	var pendingNodes, pendingEdges int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE review_status = 'pending'`).Scan(&pendingNodes)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM edges WHERE review_status = 'pending'`).Scan(&pendingEdges)
	pendingReviews = pendingNodes + pendingEdges
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM ingest_jobs WHERE status IN ('queued','processing')`).Scan(&queuedJobs)
	namespaces, _ = s.listNamespacesLocked()
	return
}

func indexNodeTx(tx *sql.Tx, node protocol.Node, vec []float32, model string, now int64) error {
	_, _ = tx.Exec(`DELETE FROM nodes_fts WHERE node_id = ?`, node.ID)
	if _, err := tx.Exec(`INSERT INTO nodes_fts(node_id, namespace, title, content) VALUES(?, ?, ?, ?)`,
		node.ID, node.Namespace, node.Title, node.Content); err != nil {
		return fmt.Errorf("fts5 insert: %w", err)
	}
	if len(vec) > 0 {
		_, err := tx.Exec(`
			INSERT INTO node_vectors(node_id, dim, model, vec, updated_at) VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(node_id) DO UPDATE SET dim = excluded.dim, model = excluded.model, vec = excluded.vec, updated_at = excluded.updated_at
		`, node.ID, len(vec), model, encodeVector(vec), now)
		if err != nil {
			return fmt.Errorf("vector upsert: %w", err)
		}
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(r rowScanner) (protocol.Node, error) {
	var (
		n          protocol.Node
		anchorJSON string
	)
	err := r.Scan(
		&n.ID, &n.Namespace, &n.Kind, &n.Title, &n.Content,
		&n.BlobHash, &anchorJSON, &n.TrustLevel, &n.Source,
		&n.ValidFrom, &n.ValidTo, &n.SupersededBy, &n.ReviewStatus, &n.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return protocol.Node{}, ErrNotFound
	}
	if err != nil {
		return protocol.Node{}, err
	}
	if anchorJSON != "" {
		var a protocol.Anchor
		if err := json.Unmarshal([]byte(anchorJSON), &a); err == nil {
			n.Anchor = &a
		}
	}
	return n, nil
}

func deriveTitle(text string) string {
	line := strings.TrimSpace(strings.Split(text, "\n")[0])
	if len(line) <= 72 {
		return line
	}
	return strings.TrimSpace(line[:69]) + "..."
}
