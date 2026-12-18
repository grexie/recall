package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// MaxFrameBytes enforces strict tunnel frame limits (16 MiB) per Section 5.
const MaxFrameBytes = 16 << 20

// RPC method names routed across yamux streams between node-1 and sentinel.
const (
	MethodPing               = "ping"
	MethodRemember           = "remember"
	MethodRecall             = "recall"
	MethodSearchDocs         = "search_docs"
	MethodLink               = "link"
	MethodForget             = "forget"
	MethodGetArtifact        = "get_artifact"
	MethodGraphSnapshot      = "graph.snapshot"
	MethodNodeUpdate         = "node.update"
	MethodNodeSupersede      = "node.supersede"
	MethodNodeMerge          = "node.merge"
	MethodReviewList         = "review.list"
	MethodReviewDecide       = "review.decide"
	MethodIngestUpload       = "ingest.upload"
	MethodIngestJobs         = "ingest.jobs"
	MethodNamespaceList      = "namespace.list"
	MethodNamespaceSetPolicy = "namespace.set_policy"
	MethodDomainList         = "domain.list"
	MethodDomainCreate       = "domain.create"
	MethodSentinelStats      = "sentinel.stats"
)

// RPCRequest is sent from node-1 (or local caller) to sentinel over a yamux stream.
type RPCRequest struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// RPCError carries structured error details across the tunnel.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// RPCResponse is returned from sentinel to node-1 over the same yamux stream.
type RPCResponse struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// WriteFrame writes a length-prefixed JSON payload to w.
func WriteFrame(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) > MaxFrameBytes {
		return fmt.Errorf("frame exceeds max limit (%d > %d)", len(data), MaxFrameBytes)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// ReadFrame reads a length-prefixed JSON payload from r.
func ReadFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(hdr[:])
	if size == 0 {
		return errors.New("empty rpc frame")
	}
	if int(size) > MaxFrameBytes {
		return fmt.Errorf("frame size %d exceeds max limit %d", size, MaxFrameBytes)
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, dst)
}
