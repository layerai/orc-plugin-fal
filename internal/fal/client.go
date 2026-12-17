package fal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/layerai/orc-plugin-fal/internal/prompt"
)

// Production endpoints.
const (
	QueueURL = "https://queue.fal.run"
	RestURL  = "https://rest.fal.ai"
)

// Credential is the name of the fal API key orc adds to fal's API calls.
const Credential = "fal"

// uploadReuse is how long a file uploaded to fal's CDN is reused before it
// is uploaded again, well inside the CDN's retention.
const uploadReuse = 24 * time.Hour

// Client submits, polls and cancels fal queue requests.
type Client struct {
	Do       Doer
	QueueURL string
	RestURL  string
	Now      func() time.Time
	Log      func(level, message string)
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) log(level, format string, args ...any) {
	if c.Log != nil {
		c.Log(level, fmt.Sprintf(format, args...))
	}
}

// Submission is a submitted request: the job to poll, and the files the
// plugin uploaded, for orc to pass back.
type Submission struct {
	Job       string
	Resources []Resource
}

// Submit uploads the asset's images, builds the model's input and submits
// it to the queue.
func (c *Client) Submit(req Request) (*Submission, error) {
	images := imageFiles(req.Inputs)

	task, err := TaskFor(req.Recipe, len(images) > 0)
	if err != nil {
		return nil, err
	}
	model, from := ChooseModel(req, task)
	if err := checkModel(model); err != nil {
		return nil, err
	}

	urls := make([]string, 0, len(images))
	var made []Resource
	for _, f := range images {
		fileURL, fresh, err := c.upload(f)
		if err != nil {
			return nil, err
		}
		urls = append(urls, fileURL)
		if fresh != nil {
			made = append(made, *fresh)
		}
	}

	call := Call{Task: task, Prompt: composePrompt(req), Text: copyText(req.Inputs), Images: urls, Params: req.Params, Axes: req.Axes}
	input, ignored, err := ModelInput(model, call)
	if err != nil {
		return nil, err
	}
	if len(ignored) > 0 {
		c.log("warn", "%s: %s takes no %s; ignoring it", req.Node, model, strings.Join(ignored, ", "))
	}

	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(HTTPRequest{
		Method: http.MethodPost, URL: c.QueueURL + "/" + model, Credential: Credential, Body: body,
		Headers: map[string]string{"Content-Type": "application/json", "Accept": "application/json"},
	})
	if err != nil {
		return nil, err
	}
	if !ok(resp.Status) {
		return nil, apiError("submitting to "+model, resp, false)
	}

	var queued struct {
		RequestID   string `json:"request_id"`
		StatusURL   string `json:"status_url"`
		ResponseURL string `json:"response_url"`
		CancelURL   string `json:"cancel_url"`
	}
	if err := json.Unmarshal(resp.Body, &queued); err != nil || queued.RequestID == "" {
		return nil, errorf(CodeInternal, "fal's reply to a submit has no request_id: %s", snippet(resp.Body))
	}

	job := Job{Model: model, RequestID: queued.RequestID, StatusURL: queued.StatusURL, ResponseURL: queued.ResponseURL, CancelURL: queued.CancelURL}
	job.fill(c.QueueURL)
	c.log("info", "%s: submitted to %s (model from %s), request %s", req.Node, model, from, queued.RequestID)

	return &Submission{Job: job.Encode(), Resources: made}, nil
}

// Status reports on a job: done with outputs, or still running.
type Status struct {
	Done     bool
	Progress float64
	Outputs  []Output
}

// Poll checks the job's status and, once it is completed, fetches the
// result.
func (c *Client) Poll(encoded string) (*Status, error) {
	job, err := DecodeJob(encoded)
	if err != nil {
		return nil, err
	}

	resp, err := c.Do(HTTPRequest{Method: http.MethodGet, URL: job.StatusURL, Credential: Credential, Headers: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return nil, err
	}
	if !ok(resp.Status) {
		return nil, apiError("checking request "+job.RequestID, resp, false)
	}

	var status struct {
		Status    string `json:"status"`
		Error     string `json:"error"`
		ErrorType string `json:"error_type"`
	}
	if err := json.Unmarshal(resp.Body, &status); err != nil {
		return nil, errorf(CodeInternal, "fal's status reply is not JSON: %s", snippet(resp.Body))
	}

	switch status.Status {
	case "IN_QUEUE":
		return &Status{Progress: 0}, nil
	case "IN_PROGRESS":
		return &Status{Progress: 0.5}, nil
	case "COMPLETED":
	default:
		return nil, errorf(CodeInternal, "request %s has unknown status %q", job.RequestID, status.Status)
	}

	// A completed request that failed is over: ending the job lets the next
	// build submit it again.
	if status.Error != "" {
		return nil, errorf(CodeRejected, "%s request %s failed (%s): %s; build again to submit it again", job.Model, job.RequestID, status.ErrorType, status.Error)
	}

	resp, err = c.Do(HTTPRequest{Method: http.MethodGet, URL: job.ResponseURL, Credential: Credential, Headers: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return nil, err
	}
	if !ok(resp.Status) {
		return nil, apiError(job.Model+" request "+job.RequestID, resp, true)
	}

	outputs, err := Outputs(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(outputs) == 0 {
		return nil, errorf(CodeRejected, "%s request %s returned no media: %s", job.Model, job.RequestID, snippet(resp.Body))
	}

	return &Status{Done: true, Progress: 1, Outputs: outputs}, nil
}

// Cancel cancels a job. A request that is already over or unknown needs no
// canceling.
func (c *Client) Cancel(encoded string) error {
	job, err := DecodeJob(encoded)
	if err != nil {
		return err
	}

	resp, err := c.Do(HTTPRequest{Method: http.MethodPut, URL: job.CancelURL, Credential: Credential, Headers: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return err
	}
	switch {
	case ok(resp.Status), resp.Status == http.StatusBadRequest, resp.Status == http.StatusNotFound:
		return nil
	}

	return apiError("canceling request "+job.RequestID, resp, false)
}

// ---- Uploads ----

// upload puts a stored file on fal's CDN, or reuses the URL it was uploaded
// to recently. It returns the resource to report for a new upload.
func (c *Client) upload(f File) (string, *Resource, error) {
	if at, fileURL, ok := parseUpload(f.ID); ok && c.now().Sub(at) < uploadReuse {
		return fileURL, nil, nil
	}

	body, err := json.Marshal(map[string]string{"content_type": f.MediaType, "file_name": fileName(f)})
	if err != nil {
		return "", nil, err
	}
	resp, err := c.Do(HTTPRequest{
		Method: http.MethodPost, URL: c.RestURL + "/storage/upload/initiate?storage_type=fal-cdn-v3", Credential: Credential, Body: body,
		Headers: map[string]string{"Content-Type": "application/json", "Accept": "application/json"},
	})
	if err != nil {
		return "", nil, err
	}
	if !ok(resp.Status) {
		return "", nil, apiError("starting an upload", resp, false)
	}

	var initiated struct {
		UploadURL string `json:"upload_url"`
		FileURL   string `json:"file_url"`
	}
	if err := json.Unmarshal(resp.Body, &initiated); err != nil || initiated.UploadURL == "" || initiated.FileURL == "" {
		return "", nil, errorf(CodeInternal, "fal's reply to an upload has no upload_url and file_url: %s", snippet(resp.Body))
	}

	// The upload URL is signed: it takes no API key.
	resp, err = c.Do(HTTPRequest{Method: http.MethodPut, URL: initiated.UploadURL, BodyRef: f.Ref, Headers: map[string]string{"Content-Type": f.MediaType}})
	if err != nil {
		return "", nil, err
	}
	if !ok(resp.Status) {
		return "", nil, apiError("uploading "+f.Ref, resp, false)
	}

	return initiated.FileURL, &Resource{Of: f.Ref, ID: formatUpload(c.now(), initiated.FileURL)}, nil
}

// An upload's ID is the time it was made and its URL: "1765900000 https://...".
func formatUpload(at time.Time, fileURL string) string {
	return strconv.FormatInt(at.Unix(), 10) + " " + fileURL
}

func parseUpload(id string) (time.Time, string, bool) {
	unix, fileURL, found := strings.Cut(id, " ")
	seconds, err := strconv.ParseInt(unix, 10, 64)
	if !found || err != nil || !strings.HasPrefix(fileURL, "https://") && !strings.HasPrefix(fileURL, "http://") {
		return time.Time{}, "", false
	}

	return time.Unix(seconds, 0), fileURL, true
}

func fileName(f File) string {
	name := strings.TrimPrefix(f.Ref, "sha256:")
	if len(name) > 16 {
		name = name[:16]
	}
	_, ext, _ := strings.Cut(f.MediaType, "/")
	ext, _, _ = strings.Cut(ext, ";")
	ext, _, _ = strings.Cut(ext, "+")
	if ext == "" || ext == "octet-stream" {
		ext = "bin"
	}
	if ext == "jpeg" {
		ext = "jpg"
	}

	return name + "." + ext
}

// ---- Inputs ----

// imageFiles lists the images an asset starts from, once each, in order of
// weight: upstream assets' outputs, materials, then each entity's named
// views and other references.
func imageFiles(inputs []Input) []File {
	var files []File
	seen := map[string]bool{}
	add := func(in Input, ref string) {
		f, found := fileOf(in, ref)
		if !found || seen[ref] || !strings.HasPrefix(f.MediaType, "image/") {
			return
		}
		seen[ref] = true
		files = append(files, f)
	}

	for _, kinds := range [][]string{{"asset"}, {"material"}, {"entity"}} {
		for _, in := range inputs {
			if !slices.Contains(kinds, in.Kind) {
				continue
			}
			views := make([]string, 0, len(in.Views))
			for view := range in.Views {
				views = append(views, view)
			}
			slices.Sort(views)
			for _, view := range views {
				add(in, in.Views[view])
			}
			for _, ref := range in.Refs {
				add(in, ref)
			}
		}
	}

	return files
}

func fileOf(in Input, ref string) (File, bool) {
	for _, f := range in.Files {
		if f.Ref == ref {
			return f, true
		}
	}
	return File{}, false
}

func composePrompt(req Request) string {
	var entities []prompt.Entity
	for _, in := range req.Inputs {
		if in.Kind == "entity" {
			entities = append(entities, prompt.Entity{Name: prompt.NodeName(in.Node), Type: in.EntityType, Prompt: in.Prompt, Palette: in.Palette})
		}
	}

	return prompt.Compose(req.Prompt, entities)
}

func copyText(inputs []Input) string {
	var texts []string
	for _, in := range inputs {
		if in.Kind == "copy" && strings.TrimSpace(in.Text) != "" {
			texts = append(texts, strings.TrimSpace(in.Text))
		}
	}

	return strings.Join(texts, "\n")
}

// checkModel refuses a model ID that would leave fal's queue path.
func checkModel(model string) error {
	if model == "" || strings.HasPrefix(model, "/") || strings.Contains(model, "..") || strings.ContainsAny(model, "?#\\ ") {
		return errorf(CodeInvalidInput, "%q is not a fal endpoint ID, like fal-ai/nano-banana-2", model)
	}
	if _, err := url.Parse("https://queue.fal.run/" + model); err != nil {
		return errorf(CodeInvalidInput, "%q is not a fal endpoint ID: %v", model, err)
	}

	return nil
}

func ok(status int) bool { return status >= 200 && status <= 299 }

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
