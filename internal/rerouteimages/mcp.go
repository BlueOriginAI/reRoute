package rerouteimages

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func tools() []any {
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	wait := map[string]any{"type": "integer", "minimum": 0, "maximum": 40, "default": 40}
	var out []any
	for _, name := range []string{"generate_image", "edit_image", "get_image_job", "cancel_image_job", "image_service_status"} {
		props := map[string]any{}
		required := []string{}
		description := "Check the reRoute local image service without generating an image."
		switch name {
		case "generate_image", "edit_image":
			props["prompt"] = text("Requested image or edit")
			required = []string{"prompt"}
			props["request_id"] = text("Reuse for the same user request. Never invent a new ID to silently retry.")
			props["wait_seconds"] = wait
			for _, key := range []string{"size", "quality", "background", "output_format"} {
				props[key] = text("Optional image generation setting")
			}
			description = "Generate or edit one image. Waits internally up to 40 seconds. Repeated request_id and inputs reuse the same job, including failures. If running, use get_image_job with default waiting. Unknown is not failed; never silently regenerate."
			if name == "edit_image" {
				props["image_paths"] = map[string]any{"type": "array", "items": text("Absolute local image path"), "minItems": 1, "maxItems": 4}
				props["mask_path"] = text("Optional absolute local mask path")
				required = append(required, "image_paths")
			}
		case "get_image_job":
			props["job_id"] = text("Existing job in this session")
			props["wait_seconds"] = wait
			props["include_image"] = map[string]any{"type": "boolean", "default": false}
			required = []string{"job_id"}
			description = "Wait for an existing job without generating another image. Only completed confirms success. Unknown means no result was confirmed."
		case "cancel_image_job":
			props["job_id"] = text("Existing job in this session")
			required = []string{"job_id"}
			description = "Cancel local execution, not necessarily upstream generation or billing. Do not resubmit automatically."
		}
		out = append(out, map[string]any{"name": name, "description": description, "inputSchema": map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}})
	}
	return out
}

// Serve speaks newline-delimited stdio MCP. Cancellation of a tool's wait does
// not cancel its image job; cancel_image_job is the explicit task cancellation.
func (e *Engine) Serve(ctx context.Context, input io.Reader, output io.Writer) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var writes, mu sync.Mutex
	var wg sync.WaitGroup
	pending := map[string]context.CancelFunc{}
	write := func(value any) { writes.Lock(); defer writes.Unlock(); _ = json.NewEncoder(output).Encode(value) }
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		var req rpcRequest
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			write(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "Invalid JSON"}})
			continue
		}
		if req.Method == "notifications/cancelled" {
			var p struct {
				ID json.RawMessage `json:"requestId"`
			}
			json.Unmarshal(req.Params, &p)
			mu.Lock()
			if cancel := pending[string(p.ID)]; cancel != nil {
				cancel()
			}
			mu.Unlock()
			continue
		}
		if len(req.ID) == 0 {
			continue
		}
		id := string(req.ID)
		callctx, cancel := context.WithCancel(ctx)
		mu.Lock()
		if _, exists := pending[id]; exists {
			mu.Unlock()
			cancel()
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32600, "message": "Duplicate active request id"}})
			continue
		}
		pending[id] = cancel
		mu.Unlock()
		wg.Add(1)
		go func(req rpcRequest) {
			defer wg.Done()
			defer cancel()
			defer func() { mu.Lock(); delete(pending, id); mu.Unlock() }()
			var result any
			var err error
			switch req.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "remocode_images", "version": "1.0.0"}, "instructions": "Image tools wait internally. Reuse request_id for the same request. Never silently regenerate a failed, cancelled or uncertain job."}
			case "ping":
				result = map[string]any{}
			case "tools/list":
				result = map[string]any{"tools": tools()}
			case "tools/call":
				var meta struct {
					Meta struct {
						ProgressToken json.RawMessage `json:"progressToken"`
					} `json:"_meta"`
				}
				_ = json.Unmarshal(req.Params, &meta)
				done, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					if len(meta.Meta.ProgressToken) == 0 || string(meta.Meta.ProgressToken) == "null" {
						return
					}
					ticker := time.NewTicker(10 * time.Second)
					defer ticker.Stop()
					started := time.Now()
					for {
						select {
						case <-done:
							return
						case <-callctx.Done():
							return
						case <-ticker.C:
							write(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progressToken": meta.Meta.ProgressToken, "progress": int(time.Since(started).Seconds()), "message": "Waiting for the existing image job"}})
						}
					}
				}()
				result, err = e.tool(callctx, req.Params)
				close(done)
				<-stopped
			default:
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
				return
			}
			if err != nil {
				result = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": err.Error()}}}
			}
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}(req)
	}
	stop()
	wg.Wait()
	return scan.Err()
}
func (e *Engine) tool(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil, errors.New("invalid tool arguments")
	}
	var args struct {
		Input
		JobID   string `json:"job_id"`
		Wait    *int   `json:"wait_seconds"`
		Include bool   `json:"include_image"`
	}
	if json.Unmarshal(p.Arguments, &args) != nil {
		return nil, errors.New("invalid tool arguments")
	}
	wait := 40
	if args.Wait != nil {
		wait = *args.Wait
	}
	if wait < 0 || wait > 40 {
		return nil, errors.New("wait_seconds must be between 0 and 40")
	}
	var value any
	var result Result
	var err error
	switch p.Name {
	case "image_service_status":
		value = e.Status()
	case "generate_image", "edit_image":
		result, err = e.Start(ctx, args.Input, p.Name == "edit_image")
		if err == nil {
			result, err = e.Get(ctx, result.JobID, time.Duration(wait)*time.Second)
		}
		value = result
	case "get_image_job":
		result, err = e.Get(ctx, args.JobID, time.Duration(wait)*time.Second)
		value = result
	case "cancel_image_job":
		result, err = e.Cancel(args.JobID)
		value = result
	default:
		return nil, errors.New("unknown image tool")
	}
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(value)
	content := []any{map[string]any{"type": "text", "text": string(b)}}
	if p.Name == "get_image_job" && args.Include && result.Status == "completed" {
		f, err := os.Open(result.Path)
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(f, (2<<20)+1))
			f.Close()
			if readErr == nil && len(data) <= 2<<20 {
				content = append(content, map[string]any{"type": "image", "mimeType": http.DetectContentType(data), "data": base64.StdEncoding.EncodeToString(data)})
			}
		}
	}
	return map[string]any{"content": content, "structuredContent": value, "isError": result.Status == "failed" || result.Status == "unknown"}, nil
}
