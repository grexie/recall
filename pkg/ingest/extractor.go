package ingest

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grexie/recall/pkg/protocol"
)

// ExtractedChunk is a normalized text segment anchored back to a raw blob.
type ExtractedChunk struct {
	Title      string
	Content    string
	Kind       string // document | media
	Anchor     *protocol.Anchor
	TrustLevel string
}

// ExtractorConfig controls Local vs Cloud API multimodal extraction providers.
type ExtractorConfig struct {
	DefaultMode    string // "local" | "cloud"
	OpenAIAPIKey   string
	OpenAIBaseURL  string
	DeepgramAPIKey string
	GeminiAPIKey   string
	WhisperBin     string // optional path to whisper-cli / whisper.cpp
	WhisperModel   string // optional path to ggml model
}

// Engine dispatches blobs to the appropriate local or cloud multimodal extractor.
type Engine struct {
	cfg    ExtractorConfig
	client *http.Client
}

func NewEngine(cfg ExtractorConfig) *Engine {
	if cfg.DefaultMode == "" {
		cfg.DefaultMode = "local"
	}
	if cfg.OpenAIBaseURL == "" {
		cfg.OpenAIBaseURL = "https://api.openai.com/v1"
	}
	return &Engine{
		cfg:    cfg,
		client: &http.Client{Timeout: 45 * time.Second},
	}
}

func (e *Engine) Mode() string {
	return e.cfg.DefaultMode
}

// Extract normalizes any supported file into anchored text chunks.
func (e *Engine) Extract(ctx context.Context, blob protocol.Blob, filePath, requestedMode string) ([]ExtractedChunk, error) {
	mode := requestedMode
	if mode == "" {
		mode = e.cfg.DefaultMode
	}
	mime := strings.ToLower(blob.MimeType)
	ext := strings.ToLower(filepath.Ext(blob.Filename))

	switch {
	case mime == "text/csv" || ext == ".csv":
		return e.extractCSV(blob, filePath)
	case strings.Contains(mime, "spreadsheetml") || ext == ".xlsx":
		return e.extractXLSX(blob, filePath)
	case strings.Contains(mime, "presentationml") || ext == ".pptx":
		return e.extractPPTX(blob, filePath)
	case strings.Contains(mime, "pdf") || ext == ".pdf":
		return e.extractPDF(ctx, blob, filePath)
	case strings.HasPrefix(mime, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp":
		return e.extractImage(ctx, blob, filePath, mode)
	case strings.HasPrefix(mime, "audio/") || ext == ".mp3" || ext == ".wav" || ext == ".m4a" || ext == ".ogg" || ext == ".flac":
		return e.extractAudioVideo(ctx, blob, filePath, mode, false)
	case strings.HasPrefix(mime, "video/") || ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".mkv":
		return e.extractAudioVideo(ctx, blob, filePath, mode, true)
	default:
		return e.extractText(blob, filePath)
	}
}

// extractText chunks plain text / Markdown / code files into ~40-line anchored windows.
func (e *Engine) extractText(blob protocol.Blob, filePath string) ([]ExtractedChunk, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	text := string(raw)
	lines := strings.Split(text, "\n")
	const window = 40
	var chunks []ExtractedChunk
	for start := 0; start < len(lines); start += window {
		end := start + window
		if end > len(lines) {
			end = len(lines)
		}
		seg := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if seg == "" {
			continue
		}
		ls, le := start+1, end
		chunks = append(chunks, ExtractedChunk{
			Title:      fmt.Sprintf("%s (L%d–L%d)", displayFilename(blob), ls, le),
			Content:    seg,
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{LineStart: &ls, LineEnd: &le},
			TrustLevel: blob.TrustLevel,
		})
	}
	if len(chunks) == 0 {
		ls, le := 1, 1
		chunks = append(chunks, ExtractedChunk{
			Title:      displayFilename(blob),
			Content:    fmt.Sprintf("Empty text document (%s, %d bytes)", blob.MimeType, blob.SizeBytes),
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{LineStart: &ls, LineEnd: &le},
			TrustLevel: blob.TrustLevel,
		})
	}
	return chunks, nil
}

// extractCSV emits sheet-range anchored chunks (e.g., Sheet1!A1:F40).
func (e *Engine) extractCSV(blob protocol.Blob, filePath string) ([]ExtractedChunk, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return e.extractText(blob, filePath)
	}
	sheetName := strings.TrimSuffix(displayFilename(blob), filepath.Ext(displayFilename(blob)))
	if sheetName == "" {
		sheetName = "Sheet1"
	}
	return chunkSheetRows(blob, sheetName, rows), nil
}

// extractXLSX parses OOXML spreadsheets natively with zero external dependencies.
func (e *Engine) extractXLSX(blob protocol.Blob, filePath string) ([]ExtractedChunk, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("open xlsx zip: %w", err)
	}
	defer zr.Close()

	sharedStrings := readXLSXSharedStrings(zr)
	var sheetFiles []*zip.File
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheetFiles = append(sheetFiles, f)
		}
	}
	sort.Slice(sheetFiles, func(i, j int) bool { return sheetFiles[i].Name < sheetFiles[j].Name })

	var chunks []ExtractedChunk
	for idx, sf := range sheetFiles {
		rows := parseXLSXSheet(sf, sharedStrings)
		if len(rows) == 0 {
			continue
		}
		name := fmt.Sprintf("Sheet%d", idx+1)
		chunks = append(chunks, chunkSheetRows(blob, name, rows)...)
	}
	if len(chunks) == 0 {
		chunks = append(chunks, ExtractedChunk{
			Title:      displayFilename(blob),
			Content:    fmt.Sprintf("Spreadsheet %s (%d bytes)", displayFilename(blob), blob.SizeBytes),
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{SheetRange: "Sheet1!A1:A1"},
			TrustLevel: blob.TrustLevel,
		})
	}
	return chunks, nil
}

func chunkSheetRows(blob protocol.Blob, sheetName string, rows [][]string) []ExtractedChunk {
	const batch = 40
	var chunks []ExtractedChunk
	for start := 0; start < len(rows); start += batch {
		end := start + batch
		if end > len(rows) {
			end = len(rows)
		}
		maxCols := 1
		var sb strings.Builder
		for i := start; i < end; i++ {
			if len(rows[i]) > maxCols {
				maxCols = len(rows[i])
			}
			sb.WriteString(strings.Join(rows[i], " | "))
			sb.WriteByte('\n')
		}
		cellRange := fmt.Sprintf("%s!A%d:%s%d", sheetName, start+1, colIndexToLetters(maxCols), end)
		chunks = append(chunks, ExtractedChunk{
			Title:      fmt.Sprintf("%s (%s)", displayFilename(blob), cellRange),
			Content:    strings.TrimSpace(sb.String()),
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{SheetRange: cellRange},
			TrustLevel: blob.TrustLevel,
		})
	}
	return chunks
}

// extractPPTX extracts slide text natively from OOXML PowerPoint decks with exact slide anchors.
func (e *Engine) extractPPTX(blob protocol.Blob, filePath string) ([]ExtractedChunk, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("open pptx zip: %w", err)
	}
	defer zr.Close()

	slideRe := regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)
	type slideEntry struct {
		num  int
		file *zip.File
	}
	var slides []slideEntry
	for _, f := range zr.File {
		if m := slideRe.FindStringSubmatch(f.Name); m != nil {
			n, _ := strconv.Atoi(m[1])
			slides = append(slides, slideEntry{num: n, file: f})
		}
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].num < slides[j].num })

	var chunks []ExtractedChunk
	for _, sl := range slides {
		rc, err := sl.file.Open()
		if err != nil {
			continue
		}
		text := extractXMLTextNodes(rc, "t")
		_ = rc.Close()
		if strings.TrimSpace(text) == "" {
			continue
		}
		num := sl.num
		chunks = append(chunks, ExtractedChunk{
			Title:      fmt.Sprintf("%s — Slide %d", displayFilename(blob), num),
			Content:    text,
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{Slide: &num},
			TrustLevel: blob.TrustLevel,
		})
	}
	if len(chunks) == 0 {
		s1 := 1
		chunks = append(chunks, ExtractedChunk{
			Title:      displayFilename(blob),
			Content:    fmt.Sprintf("Presentation %s (%d bytes)", displayFilename(blob), blob.SizeBytes),
			Kind:       protocol.KindDocument,
			Anchor:     &protocol.Anchor{Slide: &s1},
			TrustLevel: blob.TrustLevel,
		})
	}
	return chunks, nil
}

// extractPDF uses local poppler `pdftotext` when available, falling back to basic pure-Go PDF text scan.
func (e *Engine) extractPDF(ctx context.Context, blob protocol.Blob, filePath string) ([]ExtractedChunk, error) {
	if bin, err := exec.LookPath("pdftotext"); err == nil {
		cmd := exec.CommandContext(ctx, bin, "-layout", filePath, "-")
		if out, err := cmd.Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
			pages := strings.Split(string(out), "\f")
			var chunks []ExtractedChunk
			for i, p := range pages {
				trimmed := strings.TrimSpace(p)
				if trimmed == "" {
					continue
				}
				pageNum := i + 1
				chunks = append(chunks, ExtractedChunk{
					Title:      fmt.Sprintf("%s — Page %d", displayFilename(blob), pageNum),
					Content:    trimmed,
					Kind:       protocol.KindDocument,
					Anchor:     &protocol.Anchor{Page: &pageNum},
					TrustLevel: protocol.TrustBlobOCR,
				})
			}
			if len(chunks) > 0 {
				return chunks, nil
			}
		}
	}

	// Fallback pure-Go literal PDF string extractor for simple uncompressed text streams.
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	extracted := extractBasicPDFText(raw)
	p1 := 1
	if extracted == "" {
		extracted = fmt.Sprintf("PDF document %s (%d bytes). Install poppler (pdftotext) or enable Cloud API mode for full OCR.", displayFilename(blob), blob.SizeBytes)
	}
	return []ExtractedChunk{{
		Title:      fmt.Sprintf("%s — Page 1", displayFilename(blob)),
		Content:    extracted,
		Kind:       protocol.KindDocument,
		Anchor:     &protocol.Anchor{Page: &p1},
		TrustLevel: protocol.TrustBlobOCR,
	}}, nil
}

// extractImage inspects dimensions, runs local tesseract OCR or Cloud Vision API if configured, and anchors with bbox.
func (e *Engine) extractImage(ctx context.Context, blob protocol.Blob, filePath, mode string) ([]ExtractedChunk, error) {
	dims := ""
	if f, err := os.Open(filePath); err == nil {
		if cfg, format, err := image.DecodeConfig(f); err == nil {
			dims = fmt.Sprintf("%dx%d %s", cfg.Width, cfg.Height, strings.ToUpper(format))
		}
		_ = f.Close()
	}

	var parts []string
	if dims != "" {
		parts = append(parts, fmt.Sprintf("Image %s (%s, %d bytes)", displayFilename(blob), dims, blob.SizeBytes))
	} else {
		parts = append(parts, fmt.Sprintf("Image %s (%s, %d bytes)", displayFilename(blob), blob.MimeType, blob.SizeBytes))
	}

	if mode == "cloud" && e.cfg.OpenAIAPIKey != "" {
		if caption, err := e.cloudCaptionImage(ctx, blob.MimeType, filePath); err == nil && caption != "" {
			parts = append(parts, caption)
		}
	} else if bin, err := exec.LookPath("tesseract"); err == nil {
		cmd := exec.CommandContext(ctx, bin, filePath, "stdout", "--psm", "3")
		if out, err := cmd.Output(); err == nil {
			if txt := strings.TrimSpace(string(out)); txt != "" {
				parts = append(parts, "OCR Text:\n"+txt)
			}
		}
	}

	return []ExtractedChunk{{
		Title:      fmt.Sprintf("%s (Image)", displayFilename(blob)),
		Content:    strings.Join(parts, "\n\n"),
		Kind:       protocol.KindMedia,
		Anchor:     &protocol.Anchor{BBox: []float64{0, 0, 1, 1}},
		TrustLevel: protocol.TrustBlobOCR,
	}}, nil
}

// extractAudioVideo probes duration with ffprobe, extracts transcript via cloud Whisper or local whisper.cpp,
// and captures a video keyframe anchor when applicable.
func (e *Engine) extractAudioVideo(ctx context.Context, blob protocol.Blob, filePath, mode string, isVideo bool) ([]ExtractedChunk, error) {
	durationMs := e.probeDurationMs(ctx, filePath)
	keyframeID := ""
	if isVideo {
		keyframeID = fmt.Sprintf("kf_%s_0000", blob.Hash[:10])
	}

	if mode == "cloud" && e.cfg.OpenAIAPIKey != "" {
		if chunks, err := e.cloudTranscribe(ctx, blob, filePath, keyframeID); err == nil && len(chunks) > 0 {
			return chunks, nil
		}
	}

	// Local whisper.cpp CLI if configured & installed.
	if e.cfg.WhisperBin != "" && e.cfg.WhisperModel != "" {
		if chunks, err := e.localWhisper(ctx, blob, filePath, keyframeID); err == nil && len(chunks) > 0 {
			return chunks, nil
		}
	}

	startMs := int64(0)
	endMs := durationMs
	if endMs <= 0 {
		endMs = 1000
	}
	mediaLabel := "Audio"
	if isVideo {
		mediaLabel = "Video"
	}
	summary := fmt.Sprintf("%s asset %s (%s, %.1fs, %d bytes). Indexed for timestamped playback; connect whisper.cpp or Cloud API key for full speech-to-text transcripts.",
		mediaLabel, displayFilename(blob), blob.MimeType, float64(durationMs)/1000.0, blob.SizeBytes)

	return []ExtractedChunk{{
		Title:      fmt.Sprintf("%s (0:00–%s)", displayFilename(blob), formatMs(endMs)),
		Content:    summary,
		Kind:       protocol.KindMedia,
		Anchor:     &protocol.Anchor{TStartMs: &startMs, TEndMs: &endMs, KeyframeID: keyframeID},
		TrustLevel: protocol.TrustBlobOCR,
	}}, nil
}

func (e *Engine) probeDurationMs(ctx context.Context, filePath string) int64 {
	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0
	}
	cmd := exec.CommandContext(ctx, bin, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", filePath)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	sec, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || sec < 0 {
		return 0
	}
	return int64(sec * 1000)
}

func (e *Engine) cloudCaptionImage(ctx context.Context, mimeType, filePath string) (string, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	dataURI := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(raw))
	body, _ := json.Marshal(map[string]any{
		"model": "gpt-4o-mini",
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": "Transcribe any visible text accurately and describe the key visual contents concisely for search indexing."},
				{"type": "image_url", "image_url": map[string]string{"url": dataURI}},
			},
		}},
		"max_tokens": 500,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.cfg.OpenAIBaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+e.cfg.OpenAIAPIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || len(parsed.Choices) == 0 {
		return "", fmt.Errorf("cloud vision decode failed")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func (e *Engine) cloudTranscribe(ctx context.Context, blob protocol.Blob, filePath, keyframeID string) ([]ExtractedChunk, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "whisper-1")
	_ = mw.WriteField("response_format", "verbose_json")
	fw, err := mw.CreateFormFile("file", displayFilename(blob))
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(fw, f)
	_ = f.Close()
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.cfg.OpenAIBaseURL, "/")+"/audio/transcriptions", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.cfg.OpenAIAPIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var parsed struct {
		Text     string `json:"text"`
		Segments []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	var chunks []ExtractedChunk
	for _, seg := range parsed.Segments {
		t0 := int64(seg.Start * 1000)
		t1 := int64(seg.End * 1000)
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		chunks = append(chunks, ExtractedChunk{
			Title:      fmt.Sprintf("%s (%s–%s)", displayFilename(blob), formatMs(t0), formatMs(t1)),
			Content:    txt,
			Kind:       protocol.KindMedia,
			Anchor:     &protocol.Anchor{TStartMs: &t0, TEndMs: &t1, KeyframeID: keyframeID},
			TrustLevel: protocol.TrustBlobOCR,
		})
	}
	if len(chunks) == 0 && strings.TrimSpace(parsed.Text) != "" {
		t0, t1 := int64(0), int64(1000)
		chunks = append(chunks, ExtractedChunk{
			Title:      displayFilename(blob),
			Content:    strings.TrimSpace(parsed.Text),
			Kind:       protocol.KindMedia,
			Anchor:     &protocol.Anchor{TStartMs: &t0, TEndMs: &t1, KeyframeID: keyframeID},
			TrustLevel: protocol.TrustBlobOCR,
		})
	}
	return chunks, nil
}

func (e *Engine) localWhisper(ctx context.Context, blob protocol.Blob, filePath, keyframeID string) ([]ExtractedChunk, error) {
	cmd := exec.CommandContext(ctx, e.cfg.WhisperBin, "-m", e.cfg.WhisperModel, "-f", filePath, "-nt")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	txt := strings.TrimSpace(string(out))
	if txt == "" {
		return nil, fmt.Errorf("empty whisper output")
	}
	t0 := int64(0)
	t1 := e.probeDurationMs(ctx, filePath)
	return []ExtractedChunk{{
		Title:      fmt.Sprintf("%s (%s–%s)", displayFilename(blob), formatMs(t0), formatMs(t1)),
		Content:    txt,
		Kind:       protocol.KindMedia,
		Anchor:     &protocol.Anchor{TStartMs: &t0, TEndMs: &t1, KeyframeID: keyframeID},
		TrustLevel: protocol.TrustBlobOCR,
	}}, nil
}

func readXLSXSharedStrings(zr *zip.ReadCloser) []string {
	for _, f := range zr.File {
		if f.Name == "xl/sharedStrings.xml" {
			rc, err := f.Open()
			if err != nil {
				return nil
			}
			defer rc.Close()
			var sst struct {
				SI []struct {
					T string `xml:"t"`
					R []struct {
						T string `xml:"t"`
					} `xml:"r"`
				} `xml:"si"`
			}
			if err := xml.NewDecoder(rc).Decode(&sst); err != nil {
				return nil
			}
			out := make([]string, 0, len(sst.SI))
			for _, si := range sst.SI {
				if si.T != "" {
					out = append(out, si.T)
				} else {
					var sb strings.Builder
					for _, r := range si.R {
						sb.WriteString(r.T)
					}
					out = append(out, sb.String())
				}
			}
			return out
		}
	}
	return nil
}

func parseXLSXSheet(f *zip.File, shared []string) [][]string {
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()

	var sheet struct {
		Rows []struct {
			Cells []struct {
				Type string `xml:"t,attr"`
				V    string `xml:"v"`
				IS   struct {
					T string `xml:"t"`
				} `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.NewDecoder(rc).Decode(&sheet); err != nil {
		return nil
	}
	out := make([][]string, 0, len(sheet.Rows))
	for _, row := range sheet.Rows {
		vals := make([]string, 0, len(row.Cells))
		for _, c := range row.Cells {
			val := c.V
			if c.Type == "s" {
				if idx, err := strconv.Atoi(c.V); err == nil && idx >= 0 && idx < len(shared) {
					val = shared[idx]
				}
			} else if c.Type == "inlineStr" {
				val = c.IS.T
			}
			vals = append(vals, strings.TrimSpace(val))
		}
		if len(vals) > 0 {
			out = append(out, vals)
		}
	}
	return out
}

func extractXMLTextNodes(r io.Reader, localName string) string {
	dec := xml.NewDecoder(r)
	var parts []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == localName {
			var txt string
			if err := dec.DecodeElement(&txt, &se); err == nil && strings.TrimSpace(txt) != "" {
				parts = append(parts, strings.TrimSpace(txt))
			}
		}
	}
	return strings.Join(parts, " ")
}

func extractBasicPDFText(raw []byte) string {
	re := regexp.MustCompile(`\(([A-Za-z0-9 ,.;:!?\-_'":/@#%&*+=\[\]]{3,})\)`)
	matches := re.FindAllSubmatch(raw, 400)
	var parts []string
	for _, m := range matches {
		s := strings.TrimSpace(string(m[1]))
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

func colIndexToLetters(n int) string {
	if n <= 0 {
		return "A"
	}
	var out []byte
	for n > 0 {
		n--
		out = append([]byte{byte('A' + (n % 26))}, out...)
		n /= 26
	}
	return string(out)
}

func formatMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	min := totalSec / 60
	sec := totalSec % 60
	return fmt.Sprintf("%d:%02d", min, sec)
}

func displayFilename(b protocol.Blob) string {
	if b.Filename != "" {
		return b.Filename
	}
	if len(b.Hash) >= 12 {
		return b.Hash[:12]
	}
	return "artifact"
}
