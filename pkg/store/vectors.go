package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// Embedder computes dense float32 embeddings for hybrid semantic search.
type Embedder interface {
	ModelName() string
	Dimensions() int
	Embed(ctx context.Context, text string) ([]float32, error)
}

// LocalHashEmbedder is a zero-egress, deterministic feature-hashing embedder combining
// word tokens, character trigrams, and token bigrams projected onto a unit hypersphere.
// It runs fully offline inside the single recalld binary with zero external dependencies.
type LocalHashEmbedder struct {
	dim int
}

func NewLocalHashEmbedder(dim int) *LocalHashEmbedder {
	if dim <= 0 {
		dim = 256
	}
	return &LocalHashEmbedder{dim: dim}
}

func (e *LocalHashEmbedder) ModelName() string { return fmt.Sprintf("local-hash-%d", e.dim) }
func (e *LocalHashEmbedder) Dimensions() int   { return e.dim }

func (e *LocalHashEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	vec := make([]float32, e.dim)
	tokens := tokenize(text)
	if len(tokens) == 0 {
		return vec, nil
	}

	addFeature := func(feat string, weight float64) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(feat))
		sum := h.Sum64()
		idx := int(sum % uint64(e.dim))
		sign := 1.0
		if (sum>>63)&1 == 1 {
			sign = -1.0
		}
		vec[idx] += float32(sign * weight)
	}

	for i, tok := range tokens {
		addFeature("w:"+tok, 1.5)
		// Subword character trigrams capture morphological similarity (e.g., deploy/deployment).
		if len(tok) >= 4 {
			padded := "^" + tok + "$"
			for j := 0; j+3 <= len(padded); j++ {
				addFeature("g:"+padded[j:j+3], 0.45)
			}
		}
		if i+1 < len(tokens) {
			addFeature("b:"+tok+"_"+tokens[i+1], 0.85)
		}
	}

	normalizeL2(vec)
	return vec, nil
}

// OpenAIEmbedder calls an OpenAI-compatible /v1/embeddings endpoint when cloud API mode is enabled.
type OpenAIEmbedder struct {
	apiKey   string
	baseURL  string
	model    string
	dim      int
	client   *http.Client
	fallback *LocalHashEmbedder
}

func NewOpenAIEmbedder(apiKey, baseURL, model string) *OpenAIEmbedder {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if model == "" {
		model = "text-embedding-3-small"
	}
	return &OpenAIEmbedder{
		apiKey:   apiKey,
		baseURL:  strings.TrimRight(baseURL, "/"),
		model:    model,
		dim:      1536,
		client:   &http.Client{Timeout: 15 * time.Second},
		fallback: NewLocalHashEmbedder(256),
	}
}

func (e *OpenAIEmbedder) ModelName() string { return e.model }
func (e *OpenAIEmbedder) Dimensions() int   { return e.dim }

func (e *OpenAIEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if e.apiKey == "" {
		return e.fallback.Embed(ctx, text)
	}
	payload, _ := json.Marshal(map[string]any{
		"model": e.model,
		"input": text,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return e.fallback.Embed(ctx, text)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return e.fallback.Embed(ctx, text)
	}
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Data) == 0 {
		return e.fallback.Embed(ctx, text)
	}
	vec := out.Data[0].Embedding
	normalizeL2(vec)
	return vec, nil
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 2 {
			out = append(out, cur.String())
		}
		cur.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func normalizeL2(v []float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum <= 0 {
		return
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i := range v {
		v[i] *= inv
	}
}

func encodeVector(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(x))
	}
	return buf
}

func decodeVector(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na == 0 || nb == 0 {
		return 0
	}
	sim := dot / (math.Sqrt(na) * math.Sqrt(nb))
	if sim < 0 {
		return 0
	}
	if sim > 1 {
		return 1
	}
	return sim
}
