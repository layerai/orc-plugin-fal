package fal

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeFal answers the plugin's requests by method and URL, and records them.
type fakeFal struct {
	routes   map[string]*HTTPResponse
	requests []HTTPRequest
}

func (f *fakeFal) do(req HTTPRequest) (*HTTPResponse, error) {
	f.requests = append(f.requests, req)
	if resp, ok := f.routes[req.Method+" "+req.URL]; ok {
		return resp, nil
	}
	return &HTTPResponse{Status: http.StatusNotFound, Body: []byte(`{"detail":"no route"}`)}, nil
}

func reply(status int, body any) *HTTPResponse {
	data, _ := json.Marshal(body)
	return &HTTPResponse{Status: status, Body: data, Headers: map[string]string{}}
}

var now = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func client(f *fakeFal) *Client {
	return &Client{Do: f.do, QueueURL: "https://queue.fal.run", RestURL: "https://rest.fal.ai", Now: func() time.Time { return now }}
}

const frontRef = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const artRef = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func clipRequest() Request {
	return Request{
		Node:   "asset.hero_clip",
		Recipe: "video.image_to_video",
		Prompt: "the yeti waves at the gate",
		Params: map[string]any{"duration": "6s"},
		Inputs: []Input{
			{Node: "entity.yeti", Kind: "entity", EntityType: "character", Prompt: "a white yeti", Views: map[string]string{"front": frontRef}, Files: []File{{Ref: frontRef, MediaType: "image/png", Size: 10}}},
			{Node: "asset.key_art", Kind: "asset", Refs: []string{artRef}, Files: []File{{Ref: artRef, MediaType: "image/jpeg", Size: 20}}},
		},
	}
}

func TestSubmitUploadsImagesAndQueuesTheDefault(t *testing.T) {
	f := &fakeFal{routes: map[string]*HTTPResponse{
		"POST https://rest.fal.ai/storage/upload/initiate?storage_type=fal-cdn-v3": reply(200, map[string]string{"upload_url": "https://v3b.fal.media/upload/signed", "file_url": "https://v3b.fal.media/files/b/x/f.png"}),
		"PUT https://v3b.fal.media/upload/signed":                                  reply(200, map[string]string{}),
		"POST https://queue.fal.run/bytedance/seedance-2.5/image-to-video": reply(200, map[string]string{
			"request_id": "req-1", "status_url": "https://queue.fal.run/bytedance/seedance-2.5/requests/req-1/status",
			"response_url": "https://queue.fal.run/bytedance/seedance-2.5/requests/req-1", "cancel_url": "https://queue.fal.run/bytedance/seedance-2.5/requests/req-1/cancel",
		}),
	}}

	sub, err := client(f).Submit(clipRequest())
	if err != nil {
		t.Fatal(err)
	}

	// Two uploads, the key art first since the clip starts from it; the
	// signed PUT carries no API key, everything else does.
	var puts []HTTPRequest
	for _, r := range f.requests {
		if r.Method == http.MethodPut {
			puts = append(puts, r)
			if r.Credential != "" {
				t.Errorf("the signed upload got credential %q", r.Credential)
			}
		} else if r.Credential != Credential {
			t.Errorf("%s %s has no fal credential", r.Method, r.URL)
		}
	}
	if len(puts) != 2 || puts[0].BodyRef != artRef || puts[1].BodyRef != frontRef || puts[0].Headers["Content-Type"] != "image/jpeg" {
		t.Fatalf("uploads = %+v", puts)
	}
	var initiate map[string]string
	_ = json.Unmarshal(f.requests[0].Body, &initiate)
	if initiate["file_name"] != "bbbbbbbbbbbbbbbb.jpg" || initiate["content_type"] != "image/jpeg" {
		t.Errorf("initiate body = %v", initiate)
	}

	var input map[string]any
	_ = json.Unmarshal(f.requests[len(f.requests)-1].Body, &input)
	want := map[string]any{"prompt": "the yeti waves at the gate. a white yeti", "image_url": "https://v3b.fal.media/files/b/x/f.png", "duration": "6"}
	if !reflect.DeepEqual(input, want) {
		t.Errorf("input = %v, want %v", input, want)
	}

	// Both uploads are reported, with when they were made.
	if len(sub.Resources) != 2 || sub.Resources[0].Of != artRef || sub.Resources[0].ID != "1797508800 https://v3b.fal.media/files/b/x/f.png" {
		t.Errorf("resources = %+v", sub.Resources)
	}

	job, err := DecodeJob(sub.Job)
	if err != nil || job.Model != "bytedance/seedance-2.5/image-to-video" || job.StatusURL != "https://queue.fal.run/bytedance/seedance-2.5/requests/req-1/status" {
		t.Errorf("job = %+v, %v", job, err)
	}
}

func TestSubmitReusesRecentUploads(t *testing.T) {
	f := &fakeFal{routes: map[string]*HTTPResponse{
		"POST https://rest.fal.ai/storage/upload/initiate?storage_type=fal-cdn-v3": reply(200, map[string]string{"upload_url": "https://v3b.fal.media/upload/new", "file_url": "https://v3b.fal.media/files/new.png"}),
		"PUT https://v3b.fal.media/upload/new":                                     reply(200, nil),
		"POST https://queue.fal.run/custom/model":                                  reply(200, map[string]string{"request_id": "req-2"}),
	}}

	req := clipRequest()
	req.Annotations = map[string]string{AnnotationModel: "custom/model"}
	// The key art went up an hour ago; the yeti's front view two days ago.
	req.Inputs[1].Files[0].ID = formatUpload(now.Add(-time.Hour), "https://v3b.fal.media/files/art.jpg")
	req.Inputs[0].Files[0].ID = formatUpload(now.Add(-48*time.Hour), "https://v3b.fal.media/files/old.png")

	sub, err := client(f).Submit(req)
	if err != nil {
		t.Fatal(err)
	}

	uploads := 0
	for _, r := range f.requests {
		if r.Method == http.MethodPut {
			uploads++
		}
	}
	if uploads != 1 || len(sub.Resources) != 1 || sub.Resources[0].Of != frontRef {
		t.Errorf("uploads = %d, resources = %+v; want only the stale front view again", uploads, sub.Resources)
	}

	var input map[string]any
	_ = json.Unmarshal(f.requests[len(f.requests)-1].Body, &input)
	if input["image_url"] != "https://v3b.fal.media/files/art.jpg" || input["duration"] != "6" {
		t.Errorf("an unknown model's input = %v", input)
	}

	// fal left out the URLs: they come from the owner and app.
	job, _ := DecodeJob(sub.Job)
	if job.StatusURL != "https://queue.fal.run/custom/model/requests/req-2/status" {
		t.Errorf("built status URL = %s", job.StatusURL)
	}
}

func TestSubmitErrors(t *testing.T) {
	cases := map[string]struct {
		resp      *HTTPResponse
		code      string
		retryable bool
	}{
		"bad key":        {reply(401, map[string]string{"detail": "Invalid key"}), CodeUnauthorized, false},
		"validation":     {reply(422, map[string]any{"detail": []map[string]any{{"loc": []string{"body", "duration"}, "msg": "not allowed", "type": "enum"}}}), CodeInvalidInput, false},
		"content policy": {reply(422, map[string]any{"detail": []map[string]any{{"loc": []string{"body"}, "msg": "flagged", "type": "content_policy_violation"}}}), CodeRejected, false},
		"busy":           {reply(429, map[string]string{"detail": "slow down"}), CodeRateLimited, true},
		"down":           {reply(503, map[string]string{"detail": "no runner", "error_type": "runner_scheduling_failure"}), CodeUnavailable, true},
		"no balance":     {reply(403, map[string]string{"detail": "User is locked"}), CodeForbidden, false},
	}

	for name, c := range cases {
		f := &fakeFal{routes: map[string]*HTTPResponse{"POST https://queue.fal.run/fal-ai/nano-banana-2": c.resp}}
		_, err := client(f).Submit(Request{Node: "asset.key_art", Recipe: "image.key_art", Prompt: "x"})
		e, ok := asError(err)
		if !ok || e.Code != c.code || e.Retryable != c.retryable {
			t.Errorf("%s: err = %#v, want %s retryable=%v", name, err, c.code, c.retryable)
		}
	}

	f := &fakeFal{routes: map[string]*HTTPResponse{"POST https://queue.fal.run/fal-ai/nano-banana-2": reply(422, map[string]any{"detail": []map[string]any{{"loc": []string{"body", "aspect_ratio"}, "msg": "bad ratio", "type": "enum"}}})}}
	if _, err := client(f).Submit(Request{Recipe: "image.x"}); err == nil || !strings.Contains(err.Error(), "aspect_ratio: bad ratio") {
		t.Errorf("a validation error does not name the field: %v", err)
	}

	for _, model := range []string{"../admin", "a/b?x=1", "/abs", "has space"} {
		_, err := client(&fakeFal{}).Submit(Request{Recipe: "image.x", Model: model})
		if e, ok := asError(err); !ok || e.Code != CodeInvalidInput {
			t.Errorf("model %q: err = %v", model, err)
		}
	}
}

func TestPoll(t *testing.T) {
	job := Job{Model: "fal-ai/nano-banana-2", RequestID: "r", StatusURL: "https://queue.fal.run/fal-ai/nano-banana-2/requests/r/status", ResponseURL: "https://queue.fal.run/fal-ai/nano-banana-2/requests/r", CancelURL: "https://queue.fal.run/fal-ai/nano-banana-2/requests/r/cancel"}
	status := "GET " + job.StatusURL
	result := "GET " + job.ResponseURL

	poll := func(routes map[string]*HTTPResponse) (*Status, error) {
		return client(&fakeFal{routes: routes}).Poll(job.Encode())
	}

	for state, progress := range map[string]float64{"IN_QUEUE": 0, "IN_PROGRESS": 0.5} {
		s, err := poll(map[string]*HTTPResponse{status: reply(200, map[string]any{"status": state})})
		if err != nil || s.Done || s.Progress != progress {
			t.Errorf("%s = %+v, %v", state, s, err)
		}
	}

	s, err := poll(map[string]*HTTPResponse{
		status: reply(200, map[string]any{"status": "COMPLETED"}),
		result: reply(200, map[string]any{"images": []map[string]string{{"url": "https://v3b.fal.media/files/out.png", "content_type": "image/png"}}, "description": ""}),
	})
	if err != nil || !s.Done || !reflect.DeepEqual(s.Outputs, []Output{{URL: "https://v3b.fal.media/files/out.png", MediaType: "image/png"}}) {
		t.Errorf("completed = %+v, %v", s, err)
	}

	// A request that failed is over: the job ends so the next build submits
	// it again.
	_, err = poll(map[string]*HTTPResponse{
		status: reply(200, map[string]any{"status": "COMPLETED", "error": "Runner disconnected", "error_type": "runner_disconnected"}),
		result: reply(503, map[string]any{"detail": "Runner disconnected", "error_type": "runner_disconnected"}),
	})
	if e, ok := asError(err); !ok || e.Code != CodeRejected || e.Retryable || !strings.Contains(e.Message, "runner_disconnected") {
		t.Errorf("failed request = %#v", err)
	}

	// So is one whose result cannot be fetched.
	_, err = poll(map[string]*HTTPResponse{
		status: reply(200, map[string]any{"status": "COMPLETED"}),
		result: reply(500, map[string]any{"detail": "boom"}),
	})
	if e, ok := asError(err); !ok || e.Code != CodeRejected || e.Retryable {
		t.Errorf("unfetchable result = %#v", err)
	}

	// A status check that fails is kept, to poll again.
	_, err = poll(map[string]*HTTPResponse{status: reply(502, nil)})
	if e, ok := asError(err); !ok || e.Code != CodeUnavailable || !e.Retryable {
		t.Errorf("status 502 = %#v", err)
	}

	if _, err := client(&fakeFal{}).Poll("not a job"); err == nil || codeOf(err) != CodeNotFound {
		t.Errorf("a foreign job = %v", err)
	}
}

func TestCancel(t *testing.T) {
	job := Job{Model: "m/x", RequestID: "r", StatusURL: "https://q/s", ResponseURL: "https://q/r", CancelURL: "https://q/c"}
	for status, wantErr := range map[int]bool{200: false, 202: false, 400: false, 404: false, 500: true} {
		f := &fakeFal{routes: map[string]*HTTPResponse{"PUT https://q/c": reply(status, map[string]string{"status": "x"})}}
		if err := client(f).Cancel(job.Encode()); (err != nil) != wantErr {
			t.Errorf("cancel answered %d: err = %v", status, err)
		}
	}
}

func TestOutputs(t *testing.T) {
	cases := map[string][]Output{
		`{"video":{"url":"https://v3.fal.media/v.mp4","content_type":"video/mp4"},"seed":42}`: {{URL: "https://v3.fal.media/v.mp4", MediaType: "video/mp4"}},
		`{"audio":{"url":"https://fal.media/a.mp3"},"duration_ms":1200}`:                      {{URL: "https://fal.media/a.mp3"}},
		`{"audio_url":"https://fal.media/b.wav"}`:                                             {{URL: "https://fal.media/b.wav"}},
		`{"images":[{"url":"https://fal.media/1.png"},{"url":"https://fal.media/2.png"}]}`:    {{URL: "https://fal.media/1.png"}, {URL: "https://fal.media/2.png"}},
		`{"seed":1}`: nil,
	}
	for body, want := range cases {
		got, err := Outputs([]byte(body))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Outputs(%s) = %+v, %v; want %+v", body, got, err, want)
		}
	}
}

func TestJobRoundTrip(t *testing.T) {
	j := Job{Model: "fal-ai/flux/dev", RequestID: "abc"}
	j.fill("https://queue.fal.run")
	if j.ResponseURL != "https://queue.fal.run/fal-ai/flux/requests/abc" || j.CancelURL != "https://queue.fal.run/fal-ai/flux/requests/abc/cancel" {
		t.Errorf("filled job = %+v", j)
	}
	back, err := DecodeJob(j.Encode())
	if err != nil || back != j {
		t.Errorf("round trip = %+v, %v", back, err)
	}
}
