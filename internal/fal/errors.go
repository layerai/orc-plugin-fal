package fal

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// apiError turns a fal error reply into an error orc understands. ended
// says the request is over, as when fetching the result of a completed
// request: then a server error means the request failed, not that fal is
// briefly unavailable, and it must end the job so the next build submits it
// again rather than polling it forever.
func apiError(doing string, resp *HTTPResponse, ended bool) *Error {
	kind, message := detail(resp.Body)
	if message == "" {
		message = http.StatusText(resp.Status)
	}
	e := errorf(CodeUnavailable, "%s: fal returned %d: %s", doing, resp.Status, message)

	switch {
	case kind == "content_policy_violation":
		e.Code = CodeRejected
	case resp.Status == http.StatusUnauthorized:
		e.Code = CodeUnauthorized
		e.Message += " (check the fal credential: ORC_CREDENTIAL_FAL)"
	case resp.Status == http.StatusForbidden:
		e.Code = CodeForbidden
	case resp.Status == http.StatusNotFound:
		e.Code = CodeNotFound
	case resp.Status == http.StatusTooManyRequests:
		e.Code, e.Retryable = CodeRateLimited, true
		if seconds, err := strconv.Atoi(resp.Headers["retry-after"]); err == nil {
			e.RetryAfterMS = seconds * 1000
		}
	case resp.Status == http.StatusBadRequest, resp.Status == http.StatusUnprocessableEntity:
		e.Code = CodeInvalidInput
	case ended:
		e.Code = CodeRejected
		e.Message += "; build again to submit it again"
	case resp.Status >= 500:
		e.Retryable = true
	}

	return e
}

// detail reads fal's error body: a model error's detail list, or a request
// error's detail string and error_type.
func detail(body []byte) (kind, message string) {
	var reply struct {
		Detail    json.RawMessage `json:"detail"`
		ErrorType string          `json:"error_type"`
	}
	if json.Unmarshal(body, &reply) != nil || len(reply.Detail) == 0 {
		return "", snippet(body)
	}

	var text string
	if json.Unmarshal(reply.Detail, &text) == nil {
		return reply.ErrorType, text
	}

	var list []struct {
		Loc  []any  `json:"loc"`
		Msg  string `json:"msg"`
		Type string `json:"type"`
	}
	if json.Unmarshal(reply.Detail, &list) != nil || len(list) == 0 {
		return "", snippet(body)
	}

	var messages []string
	for _, d := range list {
		var loc []string
		for _, part := range d.Loc {
			if s, ok := part.(string); ok && s != "body" {
				loc = append(loc, s)
			}
		}
		if len(loc) > 0 {
			messages = append(messages, strings.Join(loc, ".")+": "+d.Msg)
		} else {
			messages = append(messages, d.Msg)
		}
		if kind == "" || d.Type == "content_policy_violation" {
			kind = d.Type
		}
	}

	return kind, strings.Join(messages, "; ")
}
