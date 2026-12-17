//go:build wasip1

// Command orc-plugin-fal is the ORC plugin for fal.ai. It builds image, video
// and audio assets with fal's queue API, sending every request through orc,
// which enforces the hosts and adds the API key the user approved.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
package main

import (
	"encoding/json"
	"errors"

	"github.com/layerai/orc/sdk"

	"github.com/layerai/orc-plugin-fal/internal/fal"
)

// Version is this plugin's version.
const Version = "0.1.0" // x-release-please-version

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:    "fal",
			Version: Version,
			Types:   []string{"generator"},
			Generator: &sdk.GeneratorInfo{
				Recipes:     []string{"image.*", "video.*", "audio.*"},
				Models:      fal.Models(),
				Annotations: []string{"fal.ai"},
			},
			Permissions: sdk.Permissions{
				Hosts: hosts,
				Credentials: []sdk.Credential{{
					Name:        fal.Credential,
					Description: "A fal API key, from https://fal.ai/dashboard/keys",
					Header:      "Authorization",
					Prefix:      "Key ",
				}},
			},
		},
		Generator: generator{},
	})
}

func main() {}

type generator struct{}

func newClient() *fal.Client {
	queueURL, restURL := endpoints()
	return &fal.Client{Do: do, QueueURL: queueURL, RestURL: restURL, Log: sdk.Log}
}

func (generator) Submit(req sdk.Request) (*sdk.Submission, error) {
	var in fal.Request
	if err := convert(req, &in); err != nil {
		return nil, err
	}

	sub, err := newClient().Submit(in)
	if err != nil {
		return nil, toSDK(err)
	}

	out := &sdk.Submission{Job: sub.Job}
	for _, r := range sub.Resources {
		out.Resources = append(out.Resources, sdk.Resource{Of: r.Of, Key: r.Key, ID: r.ID})
	}

	return out, nil
}

func (generator) Poll(job string) (*sdk.Status, error) {
	status, err := newClient().Poll(job)
	if err != nil {
		return nil, toSDK(err)
	}
	if !status.Done {
		return sdk.Running(status.Progress, 0), nil
	}

	outputs := make([]sdk.Output, 0, len(status.Outputs))
	for _, o := range status.Outputs {
		outputs = append(outputs, sdk.Output{URL: o.URL, MediaType: o.MediaType})
	}

	return sdk.Done(outputs...), nil
}

func (generator) Cancel(job string) error {
	return toSDK(newClient().Cancel(job))
}

// do sends a request through orc_http.
func do(req fal.HTTPRequest) (*fal.HTTPResponse, error) {
	resp, err := sdk.HTTP(sdk.HTTPRequest{
		Method: req.Method, URL: req.URL, Headers: req.Headers, Body: req.Body, BodyRef: req.BodyRef, Credential: req.Credential,
	})
	if err != nil {
		return nil, err
	}

	return &fal.HTTPResponse{Status: resp.Status, Headers: resp.Headers, Body: resp.Body}, nil
}

// convert copies an SDK value into the fal package's type of the same JSON
// form.
func convert(from, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, to); err != nil {
		return sdk.Errorf(sdk.CodeInternal, "reading the request: %v", err)
	}

	return nil
}

// toSDK keeps the code of a fal error, and passes orc's own errors through.
func toSDK(err error) error {
	var e *fal.Error
	if errors.As(err, &e) {
		return &sdk.Error{Code: e.Code, Message: e.Message, Retryable: e.Retryable, RetryAfterMS: e.RetryAfterMS}
	}

	return err
}
