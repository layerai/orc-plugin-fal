//go:build wasip1 && !orctest

package main

import "github.com/layerai/orc-plugin-fal/internal/fal"

// hosts are the hosts the plugin calls: fal's queue, its REST API for
// starting uploads, and its CDN, which takes the uploads at signed URLs and
// serves the outputs.
var hosts = []string{"queue.fal.run", "rest.fal.ai", "fal.media", "*.fal.media"}

// endpoints are fal's queue and REST API.
func endpoints() (queueURL, restURL string) {
	return fal.QueueURL, fal.RestURL
}
