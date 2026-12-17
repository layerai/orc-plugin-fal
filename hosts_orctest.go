//go:build wasip1 && orctest

package main

import (
	"github.com/layerai/orc/sdk"

	"github.com/layerai/orc-plugin-fal/internal/fal"
)

// hosts let the end-to-end tests point the plugin at a local fake of fal.
// Only builds with -tags orctest have them.
var hosts = []string{"queue.fal.run", "rest.fal.ai", "fal.media", "*.fal.media", "127.0.0.1", "localhost"}

// endpoints read the fake's URLs from the config, test_queue_url and
// test_rest_url, in test builds only.
func endpoints() (queueURL, restURL string) {
	queueURL, restURL = fal.QueueURL, fal.RestURL
	if v, ok := sdk.Config("test_queue_url"); ok && v != "" {
		queueURL = v
	}
	if v, ok := sdk.Config("test_rest_url"); ok && v != "" {
		restURL = v
	}

	return queueURL, restURL
}
