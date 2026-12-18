package sentinel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/grexie/recall/pkg/ingest"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/store"
)

// RPCHandler executes all sentinel RPCs arriving either from local MCP or over yamux tunnel streams.
type RPCHandler struct {
	store       *store.Store
	worker      *ingest.Worker
	identity    *Identity
	version     string
	startedAt   time.Time
	watchedDirs []string
	sem         chan struct{}
}

func NewRPCHandler(st *store.Store, worker *ingest.Worker, id *Identity, version string, watchedDirs []string) *RPCHandler {
	return &RPCHandler{
		store:       st,
		worker:      worker,
		identity:    id,
		version:     version,
		startedAt:   time.Now(),
		watchedDirs: watchedDirs,
		sem:         make(chan struct{}, 64), // per-node concurrency cap
	}
}

// Dispatch implements mcp.Dispatcher for in-process local calls.
func (h *RPCHandler) Dispatch(ctx context.Context, method string, params any, result any) error {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, rpcErr := h.execute(ctx, method, rawParams)
	if rpcErr != nil {
		return rpcErr
	}
	if result != nil && res != nil {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, result)
	}
	return nil
}

// HandleStream reads one framed RPCRequest from a yamux stream and writes back one RPCResponse.
func (h *RPCHandler) HandleStream(ctx context.Context, stream io.ReadWriteCloser) {
	defer stream.Close()

	select {
	case h.sem <- struct{}{}:
		defer func() { <-h.sem }()
	case <-ctx.Done():
		return
	}

	var req protocol.RPCRequest
	if err := protocol.ReadFrame(stream, &req); err != nil {
		return
	}

	res, rpcErr := h.execute(ctx, req.Method, req.Params)
	resp := protocol.RPCResponse{ID: req.ID}
	if rpcErr != nil {
		resp.Error = rpcErr
	} else if res != nil {
		b, err := json.Marshal(res)
		if err != nil {
			resp.Error = &protocol.RPCError{Code: http.StatusInternalServerError, Message: err.Error()}
		} else {
			resp.Result = b
		}
	}
	_ = protocol.WriteFrame(stream, resp)
}

func (h *RPCHandler) execute(ctx context.Context, method string, params json.RawMessage) (any, *protocol.RPCError) {
	if len(params) == 0 {
		params = []byte("{}")
	}
	switch method {
	case protocol.MethodPing:
		return map[string]any{
			"ok":         true,
			"node_id":    h.identity.NodeID,
			"node_name":  h.identity.NodeName,
			"version":    h.version,
			"timestamp":  time.Now().UnixMilli(),
		}, nil

	case protocol.MethodRemember:
		var req protocol.RememberRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.Remember(ctx, req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodRecall:
		var req protocol.RecallRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.Recall(ctx, req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodSearchDocs:
		var req protocol.SearchDocsRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.SearchDocs(ctx, req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodLink:
		var req protocol.LinkRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.Link(req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodForget:
		var req protocol.ForgetRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.Forget(req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodGetArtifact:
		var req protocol.GetArtifactRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := ingest.FetchArtifact(h.store, req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodGraphSnapshot:
		var req protocol.GraphSnapshotRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.GraphSnapshot(req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodNodeUpdate:
		var req protocol.UpdateNodeRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.UpdateNode(ctx, req)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodNodeSupersede:
		var req protocol.SupersedeNodeRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.SupersedeNode(req.OldID, req.NewID)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodNodeMerge:
		var req protocol.MergeNodesRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		res, err := h.store.MergeNodes(ctx, req.SourceID, req.TargetID)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodReviewList:
		res, err := h.store.ListReviewQueue()
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodReviewDecide:
		var req protocol.ReviewDecisionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		if err := h.store.DecideReview(ctx, req); err != nil {
			return nil, mapStoreErr(err)
		}
		return map[string]any{"ok": true}, nil

	case protocol.MethodIngestUpload:
		var req protocol.IngestUploadRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		raw, err := base64.StdEncoding.DecodeString(req.DataBase64)
		if err != nil {
			return nil, badReq(fmt.Errorf("decode data_base64: %w", err))
		}
		res, err := h.worker.EnqueueBytes(raw, req.Filename, req.MimeType, req.Namespace, req.TrustLevel, req.Extractor)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return res, nil

	case protocol.MethodIngestJobs:
		var req protocol.ListIngestJobsRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		jobs, err := h.store.ListIngestJobs(req.Namespace, req.Limit)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return protocol.ListIngestJobsResponse{Jobs: jobs}, nil

	case protocol.MethodNamespaceList:
		list, err := h.store.ListNamespaces()
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return map[string]any{"namespaces": list}, nil

	case protocol.MethodNamespaceSetPolicy:
		var req protocol.SetNamespacePolicyRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		cfg, err := h.store.SetNamespacePolicy(req.Namespace, req.Policy)
		if err != nil {
			return nil, badReq(err)
		}
		return cfg, nil

	case protocol.MethodDomainList:
		list, err := h.store.ListDomains()
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return protocol.ListDomainsResponse{Domains: list}, nil

	case protocol.MethodDomainCreate:
		var req protocol.CreateDomainRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badReq(err)
		}
		dom, err := h.store.CreateDomain(req)
		if err != nil {
			return nil, badReq(err)
		}
		return dom, nil

	case protocol.MethodSentinelStats:
		nc, ec, bc, bb, pr, qj, nss := h.store.Stats()
		return protocol.SentinelStatsResponse{
			NodeID:         h.identity.NodeID,
			NodeName:       h.identity.NodeName,
			Version:        h.version,
			UptimeSec:      int64(time.Since(h.startedAt).Seconds()),
			NodeCount:      nc,
			EdgeCount:      ec,
			BlobCount:      bc,
			BlobBytes:      bb,
			PendingReviews: pr,
			QueuedJobs:     qj,
			Namespaces:     nss,
			WatchedDirs:    h.watchedDirs,
			ExtractorMode:  h.worker.EngineMode(),
		}, nil

	default:
		return nil, &protocol.RPCError{Code: http.StatusNotFound, Message: fmt.Sprintf("unknown method %q", method)}
	}
}

func badReq(err error) *protocol.RPCError {
	return &protocol.RPCError{Code: http.StatusBadRequest, Message: err.Error()}
}

func mapStoreErr(err error) *protocol.RPCError {
	if errors.Is(err, store.ErrNotFound) {
		return &protocol.RPCError{Code: http.StatusNotFound, Message: err.Error()}
	}
	if errors.Is(err, store.ErrNamespaceReadOnly) || errors.Is(err, store.ErrCrossDomain) {
		return &protocol.RPCError{Code: http.StatusForbidden, Message: err.Error()}
	}
	return &protocol.RPCError{Code: http.StatusInternalServerError, Message: err.Error()}
}
