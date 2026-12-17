// Package e2e runs the plugin inside orc against a fake of fal: its queue,
// its upload API and its CDN. orc init, then orc build, then orc plan.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const apiKey = "fal_e2e"

// fakeFal is fal's queue and REST API on 127.0.0.1, and its CDN on
// localhost, so they count as different hosts, as they do in production.
type fakeFal struct {
	mu sync.Mutex

	api, cdn *httptest.Server

	submits   []submit
	uploads   []upload
	polls     map[string]int
	apiAuth   []string
	cdnAuth   []string
	failModel string
}

type submit struct {
	model string
	input map[string]any
}

type upload struct {
	contentType, fileName string
	body                  []byte
}

func newFake(t *testing.T) *fakeFal {
	f := &fakeFal{polls: map[string]int{}}

	cdn := http.NewServeMux()
	cdn.HandleFunc("PUT /upload/{n}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.cdnAuth = append(f.cdnAuth, r.Header.Get("Authorization"))
		var n int
		fmt.Sscan(r.PathValue("n"), &n)
		if n < 1 || n > len(f.uploads) || r.ContentLength != int64(len(body)) {
			http.Error(w, "unknown upload or no length", http.StatusBadRequest)
			return
		}
		f.uploads[n-1].body = body
		f.uploads[n-1].contentType = r.Header.Get("Content-Type")
	})
	cdn.HandleFunc("GET /media/{name}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.cdnAuth = append(f.cdnAuth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		name := r.PathValue("name")
		switch filepath.Ext(name) {
		case ".png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pixelPNG)
		case ".mp4":
			w.Header().Set("Content-Type", "video/mp4")
		case ".mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
		}
		fmt.Fprintf(w, "generated %s", name)
	})
	f.cdn = httptest.NewServer(cdn)
	t.Cleanup(f.cdn.Close)
	f.cdn.URL = strings.Replace(f.cdn.URL, "127.0.0.1", "localhost", 1)

	f.api = httptest.NewServer(http.HandlerFunc(f.serveAPI))
	t.Cleanup(f.api.Close)

	return f
}

func (f *fakeFal) serveAPI(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))

	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case r.Method == http.MethodPost && path == "storage/upload/initiate":
		if r.URL.Query().Get("storage_type") != "fal-cdn-v3" {
			http.Error(w, "storage_type", http.StatusBadRequest)
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.uploads = append(f.uploads, upload{fileName: req["file_name"]})
		n := len(f.uploads)
		writeJSON(w, 200, map[string]string{"upload_url": fmt.Sprintf("%s/upload/%d", f.cdn.URL, n), "file_url": fmt.Sprintf("%s/files/%d", f.cdn.URL, n)})

	case strings.Contains(path, "/requests/"):
		// Status, result and cancel URLs use the owner and app only.
		app, rest, _ := strings.Cut(path, "/requests/")
		id, op, _ := strings.Cut(rest, "/")
		if strings.Count(app, "/") != 1 {
			http.Error(w, "the endpoint path is not allowed here", http.StatusMethodNotAllowed)
			return
		}
		var s *submit
		var n int
		fmt.Sscan(strings.TrimPrefix(id, "req-"), &n)
		if n >= 1 && n <= len(f.submits) {
			s = &f.submits[n-1]
		}
		if s == nil {
			writeJSON(w, 404, map[string]string{"detail": "Request not found"})
			return
		}
		switch {
		case op == "status" && r.Method == http.MethodGet:
			f.polls[id]++
			if f.polls[id] == 1 {
				writeJSON(w, 200, map[string]any{"status": "IN_PROGRESS", "request_id": id})
				return
			}
			status := map[string]any{"status": "COMPLETED", "request_id": id}
			if s.model == f.failModel {
				status["error"], status["error_type"] = "Runner disconnected", "runner_disconnected"
			}
			writeJSON(w, 200, status)
		case op == "" && r.Method == http.MethodGet:
			if s.model == f.failModel {
				writeJSON(w, 503, map[string]string{"detail": "Runner disconnected", "error_type": "runner_disconnected"})
				return
			}
			writeJSON(w, 200, f.result(id, s.model))
		case op == "cancel" && r.Method == http.MethodPut:
			writeJSON(w, 400, map[string]string{"status": "ALREADY_COMPLETED"})
		default:
			http.NotFound(w, r)
		}

	case r.Method == http.MethodPost:
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.submits = append(f.submits, submit{model: path, input: input})
		id := fmt.Sprintf("req-%d", len(f.submits))
		parts := strings.SplitN(path, "/", 3)
		base := fmt.Sprintf("%s/%s/%s/requests/%s", f.api.URL, parts[0], parts[1], id)
		writeJSON(w, 200, map[string]any{"request_id": id, "response_url": base, "status_url": base + "/status", "cancel_url": base + "/cancel", "queue_position": 0})

	default:
		http.NotFound(w, r)
	}
}

func (f *fakeFal) result(id, model string) map[string]any {
	switch {
	case strings.Contains(model, "video"):
		return map[string]any{"video": map[string]string{"url": f.cdn.URL + "/media/" + id + ".mp4", "content_type": "video/mp4"}, "seed": 42}
	case strings.Contains(model, "speech"):
		return map[string]any{"audio": map[string]string{"url": f.cdn.URL + "/media/" + id + ".mp3"}, "duration_ms": 1500}
	}
	return map[string]any{"images": []map[string]string{{"url": f.cdn.URL + "/media/" + id + ".png", "content_type": "image/png"}}, "description": ""}
}

func (f *fakeFal) submitsTo(model string) []submit {
	var out []submit
	for _, s := range f.submits {
		if s.model == model {
			out = append(out, s)
		}
	}
	return out
}

// pixelPNG is a real one-pixel PNG, so orc stores outputs as images.
var pixelPNG = func() []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	return buf.Bytes()
}()

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- Project ----

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..")
}

func buildPlugin(t *testing.T, dir string) {
	t.Helper()

	cmd := exec.Command("go", "build", "-tags", "orctest", "-buildmode=c-shared", "-o", filepath.Join(dir, "fal.wasm"), ".")
	cmd.Dir = repoRoot()
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the plugin: %v\n%s", err, out)
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()

	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// orc runs the orc CLI pinned in go.mod and returns its output and error.
func orc(args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"tool", "orc"}, args...)...)
	cmd.Dir = repoRoot()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func mustOrc(t *testing.T, args ...string) string {
	t.Helper()

	out, err := orc(args...)
	if err != nil {
		t.Fatalf("orc %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

const assets = `version: orc/v1
kind: Asset
name: sky
recipe: image.backdrop
prompt: a night sky over snowy peaks
aspect_ratio: "16:9"
---
version: orc/v1
kind: Asset
name: key_art
recipe: image.key_art
prompt: the yeti at the festival gate
uses: [entity.yeti, entity.frostfall]
---
version: orc/v1
kind: Asset
name: hero_clip
recipe: video.image_to_video
from: asset.key_art
duration: 6s
annotations: { fal.ai/model: bytedance/seedance-2.5/us/image-to-video }
---
version: orc/v1
kind: Asset
name: vo
recipe: audio.tts
text: copy.tagline
per: locale
`

func project(t *testing.T, f *fakeFal) string {
	t.Helper()

	t.Setenv("ORC_CACHE_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ORC_CREDENTIAL_FAL", apiKey)

	root := t.TempDir()
	buildPlugin(t, root)

	write(t, root, "project.yaml", fmt.Sprintf(`version: orc/v1
kind: Project
name: fal-e2e
plugins:
  fal: { path: fal.wasm, config: { test_queue_url: %q, test_rest_url: %q } }
routes:
  generate:
    "*": fal
locales: [en, de]
`, f.api.URL, f.api.URL))
	write(t, root, "refs/yeti_front.png", string(pixelPNG)+"front view of the yeti")
	write(t, root, "entities.yaml", `version: orc/v1
kind: Entity
name: yeti
type: character
refs: { front: refs/yeti_front.png }
prompt: a white yeti with two curled horns
---
version: orc/v1
kind: Entity
name: frostfall
type: brand
palette: ["#1B3A5C", "#F2B33D"]
`)
	write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The festival is here
  de: Das Fest beginnt
`)
	write(t, root, "assets.yaml", assets)

	return root
}

func TestBuildWithFal(t *testing.T) {
	f := newFake(t)
	root := project(t, f)

	mustOrc(t, "init", "--yes", root)
	out := mustOrc(t, "build", "--yes", root)
	if !strings.Contains(out, "Build complete: 5 built") {
		t.Fatalf("build output:\n%s", out)
	}

	f.mu.Lock()

	// The API got the key orc added; the CDN got no key, for uploads or
	// downloads.
	for _, auth := range f.apiAuth {
		if auth != "Key "+apiKey {
			t.Errorf("API request with Authorization %q", auth)
		}
	}
	for _, auth := range f.cdnAuth {
		if auth != "" {
			t.Errorf("CDN request with Authorization %q", auth)
		}
	}

	// The sky has no images to start from: text to image, with its aspect
	// ratio in Nano Banana's field.
	sky := f.submitsTo("fal-ai/nano-banana-2")
	if len(sky) != 1 || sky[0].input["prompt"] != "a night sky over snowy peaks" || sky[0].input["aspect_ratio"] != "16:9" {
		t.Errorf("sky submits = %+v", sky)
	}

	// The key art starts from the yeti's front view, uploaded once, and its
	// prompt carries the yeti's description and the brand's colors.
	keyArt := f.submitsTo("fal-ai/nano-banana-2/edit")
	if len(keyArt) != 1 {
		t.Fatalf("key art submits = %+v\nall = %+v", keyArt, f.submits)
	}
	wantPrompt := "the yeti at the festival gate. a white yeti with two curled horns. frostfall brand colors: #1B3A5C, #F2B33D"
	urls, _ := keyArt[0].input["image_urls"].([]any)
	if keyArt[0].input["prompt"] != wantPrompt || len(urls) != 1 || urls[0] != f.cdn.URL+"/files/1" {
		t.Errorf("key art input = %v", keyArt[0].input)
	}
	if len(f.uploads) != 2 || !strings.HasSuffix(string(f.uploads[0].body), "front view of the yeti") || f.uploads[0].contentType != "image/png" {
		t.Fatalf("uploads = %+v", f.uploads)
	}

	// The clip goes to the model its annotation names, from the key art
	// orc downloaded and the plugin uploaded, with fal's duration format.
	clip := f.submitsTo("bytedance/seedance-2.5/us/image-to-video")
	if len(clip) != 1 || clip[0].input["image_url"] != f.cdn.URL+"/files/2" || clip[0].input["duration"] != "6" {
		t.Errorf("clip submits = %+v", clip)
	}
	if !strings.Contains(string(f.uploads[1].body), "generated req-") {
		t.Errorf("the clip did not start from the key art: %q", f.uploads[1].body)
	}

	// One voice-over per locale, in its language.
	vo := f.submitsTo("fal-ai/minimax/speech-02-hd")
	byText := map[string]map[string]any{}
	for _, s := range vo {
		byText[fmt.Sprint(s.input["text"])] = s.input
	}
	if de := byText["Das Fest beginnt"]; len(vo) != 2 || de == nil || de["language_boost"] != "German" || de["output_format"] != "url" || byText["The festival is here"]["language_boost"] != "English" {
		t.Errorf("voice-over submits = %+v", vo)
	}

	uploads, submits := len(f.uploads), len(f.submits)
	f.mu.Unlock()

	if out := mustOrc(t, "plan", root); !strings.Contains(out, "No changes. 5 outputs up to date.") {
		t.Errorf("plan after build:\n%s", out)
	}

	// Another model for the clip rebuilds the clip only. An annotation for
	// another plugin changes nothing.
	write(t, root, "assets.yaml", strings.Replace(assets, "bytedance/seedance-2.5/us/image-to-video", "fal-ai/kling-video/v3/pro/image-to-video", 1))
	out = mustOrc(t, "plan", root)
	if !strings.Contains(out, "asset.hero_clip") || !strings.Contains(out, "0 to create, 1 to rebuild") {
		t.Errorf("plan after changing the annotation:\n%s", out)
	}
	write(t, root, "assets.yaml", strings.Replace(assets, "annotations: { fal.ai/model", "annotations: { comfy.org/checkpoint: x.safetensors, fal.ai/model", 1))
	if out := mustOrc(t, "plan", root); !strings.Contains(out, "No changes.") {
		t.Errorf("another plugin's annotation rebuilds outputs:\n%s", out)
	}

	// A new prompt for the key art rebuilds it and the clip. orc passes back
	// the yeti's upload, so only the new key art goes up.
	write(t, root, "assets.yaml", strings.Replace(assets, "the yeti at the festival gate", "the yeti at the winter gate", 1))
	mustOrc(t, "build", "--yes", root)

	f.mu.Lock()
	defer f.mu.Unlock()
	if got := len(f.submits) - submits; got != 2 {
		t.Errorf("the second build submitted %d requests, want the key art and the clip", got)
	}
	if got := len(f.uploads) - uploads; got != 1 {
		t.Errorf("the second build uploaded %d files, want only the new key art", got)
	}
}

func TestAFailedRequestIsSubmittedAgain(t *testing.T) {
	f := newFake(t)
	root := project(t, f)
	write(t, root, "assets.yaml", `version: orc/v1
kind: Asset
name: sky
recipe: image.backdrop
prompt: a night sky
`)
	f.failModel = "fal-ai/nano-banana-2"

	mustOrc(t, "init", "--yes", root)
	out, err := orc("build", "--yes", root)
	if err == nil || !strings.Contains(out, "runner_disconnected") {
		t.Fatalf("a failed request: err = %v\n%s", err, out)
	}

	// The job is over, so the next build submits the sky again.
	f.mu.Lock()
	f.failModel = ""
	f.mu.Unlock()
	if out := mustOrc(t, "build", "--yes", root); !strings.Contains(out, "Build complete: 1 built") {
		t.Errorf("build after the failure:\n%s", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.submits) != 2 {
		t.Errorf("submits = %d, want the failed one and a new one", len(f.submits))
	}
}
