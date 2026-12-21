// Package rerouteimages is the local Pro image workflow. It adds task ownership
// and saved results; the gateway also verifies the device subscription before
// executing an image request.
package rerouteimages

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/remocode/reroute/internal/gallery"
	_ "golang.org/x/image/webp"
)

type Settings struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model"`
}

const DefaultModel = "gpt-image-2.5-sunburst"

func ReadSettings(dir string) (Settings, error) {
	b, err := os.ReadFile(filepath.Join(dir, "image-mcp-settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return Settings{Model: DefaultModel}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if json.Unmarshal(b, &s) != nil {
		return s, errors.New("invalid image MCP settings")
	}
	if s.Model == "" {
		s.Model = DefaultModel
	}
	return s, nil
}
func SaveSettings(dir string, s Settings) error {
	if len(s.Model) > 200 || strings.TrimSpace(s.Model) == "" || strings.ContainsAny(s.Model, "\r\n\x00") {
		return errors.New("invalid image model")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return privateFile(dir, "image-mcp-settings.json", b, false)
}

type Input struct {
	Prompt       string   `json:"prompt"`
	RequestID    string   `json:"request_id,omitempty"`
	Images       []string `json:"image_paths,omitempty"`
	Mask         string   `json:"mask_path,omitempty"`
	Size         string   `json:"size,omitempty"`
	Quality      string   `json:"quality,omitempty"`
	Background   string   `json:"background,omitempty"`
	OutputFormat string   `json:"output_format,omitempty"`
}
type Result struct {
	JobID                   string  `json:"job_id"`
	Status                  string  `json:"status"`
	Path                    string  `json:"path,omitempty"`
	ErrorCode               string  `json:"error_code,omitempty"`
	Message                 string  `json:"message,omitempty"`
	RetryAction             string  `json:"retry_action,omitempty"`
	UpstreamMayHaveExecuted bool    `json:"upstream_may_have_executed"`
	Attempts                int     `json:"attempts"`
	ElapsedSeconds          float64 `json:"elapsed_seconds"`
	HistorySaved            bool    `json:"history_saved"`
}
type task struct {
	edit        bool
	result      Result
	fingerprint string
	started     time.Time
	done        chan struct{}
	cancel      context.CancelFunc
}
type Engine struct {
	mu        sync.Mutex
	jobs      map[string]*task
	requests  map[string]string
	Dir       string
	Settings  func() (Settings, error)
	Authorize func(context.Context) error
	Endpoint  func() (string, string, error)
	HTTP      *http.Client
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func New(dir string) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{Dir: dir, jobs: map[string]*task{}, requests: map[string]string{}, ctx: ctx, cancel: cancel, HTTP: &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (e *Engine) Close() { e.cancel(); e.wg.Wait() }
func (e *Engine) Status() map[string]any {
	s, err := e.Settings()
	out := map[string]any{"enabled": s.Enabled, "model": s.Model, "available": false, "job_statistics": historyStats(e.Dir)}
	if err != nil {
		out["message"] = err.Error()
		return out
	}
	endpoint, token, err := e.Endpoint()
	if err != nil {
		out["message"] = err.Error()
		return out
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		out["message"] = "image gateway must use an explicit loopback address"
		return out
	}
	ctx, cancel := context.WithTimeout(e.ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(endpoint, "/")+"/v1/models", nil)
	if err != nil {
		return out
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := e.HTTP.Do(req)
	if err != nil {
		out["message"] = "image gateway is offline"
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		out["message"] = "gateway key was not accepted"
		return out
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&models) != nil {
		return out
	}
	for _, model := range models.Data {
		if model.ID == s.Model {
			out["model_authorized"] = true
			out["available"] = s.Enabled
			break
		}
	}
	return out
}
func enum(value string, allowed ...string) bool {
	if value == "" {
		return true
	}
	for _, v := range allowed {
		if value == v {
			return true
		}
	}
	return false
}
func inputFiles(in Input, edit bool) ([][]byte, error) {
	if strings.TrimSpace(in.Prompt) == "" || len(in.Prompt) > 100000 {
		return nil, errors.New("prompt is required and must be under 100 KB")
	}
	if len(in.RequestID) > 256 {
		return nil, errors.New("request_id is too long")
	}
	if !enum(in.Size, "auto", "1024x1024", "1536x1024", "1024x1536") || !enum(in.Quality, "auto", "low", "medium", "high") || !enum(in.Background, "auto", "opaque", "transparent") || !enum(in.OutputFormat, "png", "jpeg", "webp") {
		return nil, errors.New("unsupported image option")
	}
	if edit && (len(in.Images) < 1 || len(in.Images) > 4) || !edit && (len(in.Images) > 0 || in.Mask != "") {
		return nil, errors.New("editing requires one to four image paths")
	}
	paths := append([]string(nil), in.Images...)
	if in.Mask != "" {
		paths = append(paths, in.Mask)
	}
	var files [][]byte
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return nil, errors.New("input images must use absolute local paths")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, errors.New("input image is unavailable")
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
			f.Close()
			return nil, errors.New("input image exceeds 20 MiB or is not a file")
		}
		b, err := io.ReadAll(io.LimitReader(f, (20<<20)+1))
		f.Close()
		if err != nil || len(b) > 20<<20 {
			return nil, errors.New("input image exceeds 20 MiB")
		}
		_, format, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || !enum(format, "png", "jpeg", "webp") {
			return nil, errors.New("input must be PNG, JPEG or WebP")
		}
		files = append(files, b)
	}
	return files, nil
}
func (e *Engine) Start(ctx context.Context, in Input, edit bool) (Result, error) {
	files, err := inputFiles(in, edit)
	if err != nil {
		return Result{}, err
	}
	identity := in
	identity.RequestID = ""
	b, _ := json.Marshal(identity)
	hash := sha256.New()
	hash.Write(b)
	if edit {
		hash.Write([]byte("edit"))
	}
	for _, file := range files {
		sum := sha256.Sum256(file)
		hash.Write(sum[:])
	}
	fingerprint := hex.EncodeToString(hash.Sum(nil))
	key := in.RequestID
	if key == "" {
		key = "auto:" + fingerprint
	} else {
		key = "id:" + key
	}
	e.mu.Lock()
	if id, ok := e.requests[key]; ok {
		j := e.jobs[id]
		if j.fingerprint != fingerprint {
			e.mu.Unlock()
			return Result{}, errors.New("request_id was already used with different input")
		}
		result := e.resultLocked(j)
		e.mu.Unlock()
		return result, nil
	}
	e.mu.Unlock()
	settings, err := e.Settings()
	if err != nil {
		return Result{}, err
	}
	if !settings.Enabled {
		return Result{}, errors.New("image MCP is disabled")
	}
	if e.Authorize != nil {
		if err := e.Authorize(ctx); err != nil {
			return Result{}, err
		}
	}
	endpoint, token, err := e.Endpoint()
	if err != nil {
		return Result{}, err
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		return Result{}, errors.New("image gateway must use an explicit loopback address")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if id, ok := e.requests[key]; ok {
		j := e.jobs[id]
		if j.fingerprint != fingerprint {
			return Result{}, errors.New("request_id was already used with different input")
		}
		return e.resultLocked(j), nil
	}
	if e.ctx.Err() != nil {
		return Result{}, errors.New("image session closed")
	}
	running := 0
	for _, j := range e.jobs {
		select {
		case <-j.done:
		default:
			running++
		}
	}
	if running >= 2 {
		return Result{}, errors.New("at most two image jobs may run at once")
	}
	if len(e.jobs) >= 1024 {
		return Result{}, errors.New("this image session has reached its task limit")
	}
	jobctx, cancel := context.WithCancel(e.ctx)
	id := uuid.NewString()
	j := &task{edit: edit, result: Result{JobID: id, Status: "running", Attempts: 1}, fingerprint: fingerprint, started: time.Now(), done: make(chan struct{}), cancel: cancel}
	e.jobs[id] = j
	e.requests[key] = id
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		e.run(jobctx, j, in, edit, files, settings.Model, endpoint, token)
	}()
	return e.resultLocked(j), nil
}
func (e *Engine) resultLocked(j *task) Result {
	r := j.result
	if r.Status == "running" {
		r.ElapsedSeconds = time.Since(j.started).Seconds()
	}
	return r
}
func (e *Engine) Get(ctx context.Context, id string, wait time.Duration) (Result, error) {
	e.mu.Lock()
	j := e.jobs[id]
	e.mu.Unlock()
	if j == nil {
		return Result{}, errors.New("job not found in this MCP session; do not resubmit it automatically")
	}
	if wait > 40*time.Second {
		wait = 40 * time.Second
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-j.done:
		case <-timer.C:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resultLocked(j), nil
}
func (e *Engine) Cancel(id string) (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	j := e.jobs[id]
	if j == nil {
		return Result{}, errors.New("job not found in this MCP session")
	}
	if j.result.Status == "running" {
		j.cancel()
		j.result.Status = "cancelled"
		j.result.Message = "Local request cancelled; upstream execution or billing may continue"
		j.result.UpstreamMayHaveExecuted = true
		j.result.RetryAction = "ask_user_before_new_request"
		j.result.ElapsedSeconds = time.Since(j.started).Seconds()
	}
	return e.resultLocked(j), nil
}
func (e *Engine) finish(j *task, result Result) {
	e.mu.Lock()
	if j.result.Status == "cancelled" {
		result = j.result
	}
	result.ElapsedSeconds = time.Since(j.started).Seconds()
	j.result = result
	e.mu.Unlock()
	saved := saveHistory(e.Dir, j, result)
	e.mu.Lock()
	j.result.HistorySaved = saved
	close(j.done)
	e.mu.Unlock()
}
func (e *Engine) run(ctx context.Context, j *task, in Input, edit bool, files [][]byte, model, endpoint, token string) {
	e.mu.Lock()
	id := j.result.JobID
	e.mu.Unlock()
	result := Result{JobID: id, Status: "unknown", Attempts: 1, UpstreamMayHaveExecuted: true, RetryAction: "ask_user_before_new_request"}
	_ = saveHistory(e.Dir, j, Result{JobID: id, Status: "running", Attempts: 1})
	defer func() { e.finish(j, result) }()
	var body io.Reader
	contentType := "application/json"
	path := "/v1/images/generations"
	fields := map[string]string{"model": model, "prompt": in.Prompt, "size": in.Size, "quality": in.Quality, "background": in.Background, "output_format": in.OutputFormat}
	if edit {
		path = "/v1/images/edits"
		buf := &bytes.Buffer{}
		writer := multipart.NewWriter(buf)
		for key, value := range fields {
			if value != "" {
				writer.WriteField(key, value)
			}
		}
		for i, b := range files {
			field := "image[]"
			if i >= len(in.Images) {
				field = "mask"
			}
			_, format, _ := image.DecodeConfig(bytes.NewReader(b))
			part, err := writer.CreateFormFile(field, fmt.Sprintf("input-%d.%s", i, format))
			if err != nil {
				result.Status = "failed"
				result.ErrorCode = "invalid_input"
				return
			}
			part.Write(b)
		}
		writer.Close()
		body = buf
		contentType = writer.FormDataContentType()
	} else {
		value := map[string]any{"n": 1, "response_format": "b64_json"}
		for k, v := range fields {
			if v != "" {
				value[k] = v
			}
		}
		b, _ := json.Marshal(value)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+path, body)
	if err != nil {
		result.ErrorCode = "request_invalid"
		return
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Reroute-Image-Policy", "no-replay")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		result.ErrorCode = "image_response_read_failed"
		result.Message = "Image result was not confirmed; do not automatically submit another request"
		return
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
	if err != nil || len(b) > 64<<20 {
		result.ErrorCode = "image_response_read_failed"
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.ErrorCode = "image_request_rejected"
		result.Message = fmt.Sprintf("Image service returned HTTP %d", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			result.Status = "failed"
			result.UpstreamMayHaveExecuted = false
		}
		return
	}
	var response struct {
		Data []struct {
			Image string `json:"b64_json"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &response) != nil || len(response.Data) != 1 || response.Data[0].Image == "" {
		result.ErrorCode = "image_result_missing"
		return
	}
	data, err := base64.StdEncoding.DecodeString(response.Data[0].Image)
	if err != nil || len(data) > 64<<20 {
		result.ErrorCode = "image_result_missing"
		return
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !enum(format, "png", "jpeg", "webp") {
		result.ErrorCode = "image_result_missing"
		return
	}
	if ctx.Err() != nil {
		return
	}
	saved, saveErr := (gallery.Store{Dir: e.Dir}).Save(data, in.Prompt, model)
	if saved.Name == "" {
		result.Status = "failed"
		result.ErrorCode = "image_save_failed"
		return
	}
	if saveErr != nil {
		result.Message = "Image saved; prompt metadata could not be saved"
	}
	result.Status = "completed"
	result.Path = filepath.Join(e.Dir, saved.Name)
	result.UpstreamMayHaveExecuted = true
	result.RetryAction = "none"
}
func privateFile(dir, name string, data []byte, exclusive bool) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if exclusive {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	f, err := os.CreateTemp(dir, ".image-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
