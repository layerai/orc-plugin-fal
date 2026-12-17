package fal

import (
	"encoding/json"
)

// mediaKeys are the result fields fal models put their media in, in the
// order outputs are reported.
var mediaKeys = []string{"images", "image", "videos", "video", "audios", "audio", "audio_url", "audio_file", "model_mesh"}

// Outputs reads the media files from a model's result.
func Outputs(body []byte) ([]Output, error) {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errorf(CodeInternal, "the result is not a JSON object: %s", snippet(body))
	}

	var outputs []Output
	for _, key := range mediaKeys {
		raw, ok := result[key]
		if !ok {
			continue
		}
		outputs = append(outputs, files(raw)...)
	}

	return outputs, nil
}

// files reads a File object, a list of them, or a bare URL.
func files(raw json.RawMessage) []Output {
	type file struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
	}

	var one file
	if json.Unmarshal(raw, &one) == nil && one.URL != "" {
		return []Output{{URL: one.URL, MediaType: one.ContentType}}
	}

	var many []file
	if json.Unmarshal(raw, &many) == nil {
		var out []Output
		for _, f := range many {
			if f.URL != "" {
				out = append(out, Output{URL: f.URL, MediaType: f.ContentType})
			}
		}
		return out
	}

	var bare string
	if json.Unmarshal(raw, &bare) == nil && bare != "" {
		return []Output{{URL: bare}}
	}

	return nil
}
