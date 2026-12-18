package ingest

import (
	"encoding/base64"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/store"
)

// FetchArtifact progressively fetches a raw blob or an anchored slice (line range, spreadsheet range, page, or media bytes).
func FetchArtifact(st *store.Store, req protocol.GetArtifactRequest) (protocol.GetArtifactResponse, error) {
	if req.BlobID == "" {
		return protocol.GetArtifactResponse{}, fmt.Errorf("blob_id is required")
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > 8<<20 {
		maxBytes = 4 << 20 // 4 MiB default progressive fetch window
	}

	blob, raw, err := st.ReadBlobBytes(req.BlobID)
	if err != nil {
		return protocol.GetArtifactResponse{}, err
	}

	resp := protocol.GetArtifactResponse{
		Blob:       blob,
		Anchor:     req.Anchor,
		MimeType:   blob.MimeType,
		TotalBytes: blob.SizeBytes,
	}

	mime := strings.ToLower(blob.MimeType)
	ext := strings.ToLower(filepath.Ext(blob.Filename))

	// Text line-range slice
	if req.Anchor != nil && req.Anchor.LineStart != nil && (strings.HasPrefix(mime, "text/") || ext == ".md" || ext == ".txt" || ext == ".json" || ext == ".go" || ext == ".ts") {
		lines := strings.Split(string(raw), "\n")
		start := *req.Anchor.LineStart - 1
		if start < 0 {
			start = 0
		}
		end := len(lines)
		if req.Anchor.LineEnd != nil && *req.Anchor.LineEnd < end {
			end = *req.Anchor.LineEnd
		}
		if start < len(lines) && start <= end {
			resp.SliceText = strings.Join(lines[start:end], "\n")
			if !req.Raw {
				return resp, nil
			}
		}
	}

	// CSV sheet-range slice (e.g., Sheet1!A1:F40)
	if req.Anchor != nil && req.Anchor.SheetRange != "" && (mime == "text/csv" || ext == ".csv") {
		if sliced, err := sliceCSVRange(raw, req.Anchor.SheetRange); err == nil {
			resp.SliceText = sliced
			if !req.Raw {
				return resp, nil
			}
		}
	}

	// If text-based and no anchor requested, provide SliceText directly (bounded).
	if strings.HasPrefix(mime, "text/") || mime == "application/json" || ext == ".md" || ext == ".csv" {
		if len(raw) > maxBytes {
			resp.SliceText = string(raw[:maxBytes])
			resp.Truncated = true
		} else {
			resp.SliceText = string(raw)
		}
		if !req.Raw {
			return resp, nil
		}
	}

	// Binary or explicitly requested raw payload (bounded by maxBytes for progressive fetch).
	payload := raw
	if len(payload) > maxBytes {
		payload = payload[:maxBytes]
		resp.Truncated = true
	}
	resp.DataBase64 = base64.StdEncoding.EncodeToString(payload)
	return resp, nil
}

var rangeRe = regexp.MustCompile(`(?:.+!)?([A-Z]+)(\d+):([A-Z]+)(\d+)`)

func sliceCSVRange(raw []byte, sheetRange string) (string, error) {
	m := rangeRe.FindStringSubmatch(strings.ToUpper(sheetRange))
	if m == nil {
		return string(raw), nil
	}
	c1 := lettersToColIndex(m[1])
	r1, _ := strconv.Atoi(m[2])
	c2 := lettersToColIndex(m[3])
	r2, _ := strconv.Atoi(m[4])

	reader := csv.NewReader(strings.NewReader(string(raw)))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return "", err
	}

	var out strings.Builder
	for r := r1 - 1; r < r2 && r < len(rows); r++ {
		if r < 0 {
			continue
		}
		row := rows[r]
		var cells []string
		for c := c1; c <= c2 && c < len(row); c++ {
			cells = append(cells, row[c])
		}
		out.WriteString(strings.Join(cells, ","))
		out.WriteByte('\n')
	}
	return strings.TrimSpace(out.String()), nil
}

func lettersToColIndex(col string) int {
	val := 0
	for _, ch := range col {
		val = val*26 + int(ch-'A'+1)
	}
	return val - 1
}

// DetectMimeType guesses a reasonable MIME type from filename extension + sniffed bytes.
func DetectMimeType(filename string, sample []byte) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt", ".log":
		return "text/plain"
	case ".csv":
		return "text/csv"
	case ".json":
		return "application/json"
	case ".pdf":
		return "application/pdf"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	}
	if len(sample) > 0 {
		// Check if UTF-8 printable text.
		isText := true
		for _, b := range sample {
			if b == 0 {
				isText = false
				break
			}
		}
		if isText {
			return "text/plain"
		}
	}
	return "application/octet-stream"
}

// IngestFile reads a local file into the content-addressed blob store and enqueues an async ingest job.
func IngestFile(st *store.Store, worker *Worker, filePath, namespace, extractor string) (protocol.IngestUploadResponse, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return protocol.IngestUploadResponse{}, err
	}
	filename := filepath.Base(filePath)
	mimeType := DetectMimeType(filename, raw)
	return worker.EnqueueBytes(raw, filename, mimeType, namespace, protocol.TrustBlobOCR, extractor)
}
