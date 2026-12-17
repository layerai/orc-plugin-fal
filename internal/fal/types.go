// Package fal builds orc assets with fal.ai's queue API. It knows nothing of
// the orc SDK, which compiles only to WebAssembly: the plugin's main package
// converts the SDK's types to these, which have the same JSON form, and
// sends HTTP requests through orc for it.
package fal

import "fmt"

// Request asks for one asset instance, as orc sends it.
type Request struct {
	Node        string            `json:"node"`
	Recipe      string            `json:"recipe"`
	Model       string            `json:"model,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Prompt      string            `json:"prompt,omitempty"`
	Params      map[string]any    `json:"params,omitempty"`
	Axes        map[string]string `json:"axes,omitempty"`
	Inputs      []Input           `json:"inputs,omitempty"`
}

// Input is one thing the asset is built from.
type Input struct {
	Node       string            `json:"node"`
	Kind       string            `json:"kind"`
	Refs       []string          `json:"refs,omitempty"`
	Views      map[string]string `json:"views,omitempty"`
	Files      []File            `json:"files,omitempty"`
	EntityType string            `json:"entity_type,omitempty"`
	Prompt     string            `json:"prompt,omitempty"`
	Palette    []string          `json:"palette,omitempty"`
	Text       string            `json:"text,omitempty"`
}

// File describes a stored file. ID is what this plugin reported for it
// before: when it was uploaded to fal and its URL there.
type File struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
	ID        string `json:"id,omitempty"`
}

// Resource is something the plugin made on fal for a thing orc knows, here
// an uploaded file, which orc passes back as the file's ID.
type Resource struct {
	Of  string `json:"of,omitempty"`
	Key string `json:"key,omitempty"`
	ID  string `json:"id"`
}

// Output is a produced file at a URL orc downloads.
type Output struct {
	URL       string `json:"url"`
	MediaType string `json:"media_type,omitempty"`
}

// Error codes orc understands, as in the orc SDK.
const (
	CodeInvalidInput = "invalid_input"
	CodeUnauthorized = "unauthorized"
	CodeForbidden    = "forbidden"
	CodeNotFound     = "not_found"
	CodeRateLimited  = "rate_limited"
	CodeUnavailable  = "unavailable"
	CodeRejected     = "rejected"
	CodeInternal     = "internal"
)

// Error is an error with a code orc understands and whether to retry.
type Error struct {
	Code         string
	Message      string
	Retryable    bool
	RetryAfterMS int
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// HTTPRequest is a request orc makes for the plugin. Credential names the
// approved credential orc adds; BodyRef streams a stored file as the body.
type HTTPRequest struct {
	Method     string
	URL        string
	Headers    map[string]string
	Body       []byte
	BodyRef    string
	Credential string
}

// HTTPResponse is the reply; a non-2xx status is not an error.
type HTTPResponse struct {
	Status  int
	Headers map[string]string
	Body    []byte
}

// Doer makes requests, through orc in the plugin and a fake in tests.
type Doer func(HTTPRequest) (*HTTPResponse, error)
