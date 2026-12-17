package fal

import (
	"encoding/json"
	"strings"
)

// Job is a submitted queue request: everything Poll and Cancel need, since
// each plugin call starts fresh. fal's status, response and cancel URLs use
// the endpoint's owner and app only (fal-ai/flux, not fal-ai/flux/dev), so
// the plugin keeps the URLs fal returned rather than building them.
type Job struct {
	Model       string `json:"model"`
	RequestID   string `json:"request_id"`
	StatusURL   string `json:"status_url"`
	ResponseURL string `json:"response_url"`
	CancelURL   string `json:"cancel_url"`
}

// fill builds any URL fal left out from the owner and app.
func (j *Job) fill(queueURL string) {
	parts := strings.Split(j.Model, "/")
	if len(parts) > 2 {
		parts = parts[:2]
	}
	base := queueURL + "/" + strings.Join(parts, "/") + "/requests/" + j.RequestID

	if j.ResponseURL == "" {
		j.ResponseURL = base
	}
	if j.StatusURL == "" {
		j.StatusURL = base + "/status"
	}
	if j.CancelURL == "" {
		j.CancelURL = base + "/cancel"
	}
}

// Encode returns the job ID orc records.
func (j Job) Encode() string {
	data, _ := json.Marshal(j)
	return string(data)
}

// DecodeJob reads a job ID.
func DecodeJob(encoded string) (Job, error) {
	var j Job
	if err := json.Unmarshal([]byte(encoded), &j); err != nil || j.RequestID == "" || j.StatusURL == "" || j.ResponseURL == "" || j.CancelURL == "" {
		return Job{}, errorf(CodeNotFound, "%q is not a job this plugin made", encoded)
	}

	return j, nil
}
