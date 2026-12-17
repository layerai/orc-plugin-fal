package fal

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestTaskFor(t *testing.T) {
	cases := []struct {
		recipe    string
		hasImages bool
		want      Task
	}{
		{"image.key_art", false, TextToImage},
		{"image.variation", true, EditImage},
		{"video.image_to_video", true, ImageToVideo},
		{"video.teaser", false, TextToVideo},
		{"audio.tts", false, TextToSpeech},
		{"audio.tts", true, TextToSpeech},
	}
	for _, c := range cases {
		if got, err := TaskFor(c.recipe, c.hasImages); err != nil || got != c.want {
			t.Errorf("TaskFor(%s, %v) = %s, %v; want %s", c.recipe, c.hasImages, got, err, c.want)
		}
	}

	if _, err := TaskFor("3d.mesh", false); err == nil || codeOf(err) != CodeInvalidInput {
		t.Errorf("a 3d recipe = %v, want invalid_input", err)
	}
}

func TestChooseModel(t *testing.T) {
	req := Request{Recipe: "video.image_to_video"}
	if got, from := ChooseModel(req, ImageToVideo); got != "bytedance/seedance-2.5/image-to-video" || !strings.Contains(from, "default") {
		t.Errorf("default = %s from %s", got, from)
	}

	req.Model = "fal-ai/kling-video/v3/pro/image-to-video"
	if got, from := ChooseModel(req, ImageToVideo); got != req.Model || from != "the route" {
		t.Errorf("route model = %s from %s", got, from)
	}

	req.Annotations = map[string]string{"fal.ai/model": "bytedance/seedance-2.5/us/image-to-video"}
	if got, from := ChooseModel(req, ImageToVideo); got != "bytedance/seedance-2.5/us/image-to-video" || !strings.Contains(from, "annotation") {
		t.Errorf("annotated model = %s from %s", got, from)
	}

	// Every default has an adapter, and describe lists them all.
	listed := map[string]bool{}
	for _, models := range Models() {
		for _, m := range models {
			listed[m] = true
		}
	}
	for task, model := range Defaults {
		if _, ok := adapters[model]; !ok {
			t.Errorf("the default for %s, %s, has no adapter", task, model)
		}
		if !listed[model] {
			t.Errorf("describe does not list the default for %s, %s", task, model)
		}
	}
}

func TestModelInput(t *testing.T) {
	images := []string{"https://v3b.fal.media/files/a.png", "https://v3b.fal.media/files/b.png"}

	cases := map[string]struct {
		model       string
		call        Call
		want        map[string]any
		wantIgnored []string
	}{
		"nano banana text to image": {
			"fal-ai/nano-banana-2",
			Call{Task: TextToImage, Prompt: "key art", Params: map[string]any{"aspect_ratio": "9:16", "seed": 7, "count": 2, "negative_prompt": "blur", "resolution": "2K"}},
			map[string]any{"prompt": "key art", "aspect_ratio": "9:16", "seed": 7, "num_images": 2, "resolution": "2K"},
			[]string{"negative_prompt"},
		},
		"nano banana edit": {
			"fal-ai/nano-banana-2/edit",
			Call{Task: EditImage, Prompt: "at dawn", Images: images},
			map[string]any{"prompt": "at dawn", "image_urls": images},
			nil,
		},
		"seedance image to video": {
			"bytedance/seedance-2.5/image-to-video",
			Call{Task: ImageToVideo, Prompt: "the yeti waves", Images: images, Params: map[string]any{"duration": "6s", "aspect_ratio": "9:16", "seed": 1, "generate_audio": false}},
			map[string]any{"prompt": "the yeti waves", "image_url": images[0], "duration": "6", "generate_audio": false},
			[]string{"aspect_ratio", "seed"},
		},
		"seedance text to video": {
			"bytedance/seedance-2.5/text-to-video",
			Call{Task: TextToVideo, Prompt: "snowfall", Params: map[string]any{"duration": 10, "aspect_ratio": "16:9"}},
			map[string]any{"prompt": "snowfall", "duration": "10", "aspect_ratio": "16:9"},
			nil,
		},
		"minimax speech in German": {
			"fal-ai/minimax/speech-02-hd",
			Call{Task: TextToSpeech, Prompt: "warm voice", Text: "Das Fest beginnt", Axes: map[string]string{"locale": "de"}, Params: map[string]any{"voice_setting": map[string]any{"voice_id": "Wise_Woman"}, "duration": "3s"}},
			map[string]any{"text": "Das Fest beginnt", "output_format": "url", "language_boost": "German", "voice_setting": map[string]any{"voice_id": "Wise_Woman"}},
			[]string{"duration"},
		},
		"minimax speech in an unknown locale": {
			"fal-ai/minimax/speech-02-hd",
			Call{Task: TextToSpeech, Text: "hello", Axes: map[string]string{"locale": "xx-YY"}},
			map[string]any{"text": "hello", "output_format": "url", "language_boost": "auto"},
			nil,
		},
		"another image to video model": {
			"fal-ai/kling-video/v3/pro/image-to-video",
			Call{Task: ImageToVideo, Prompt: "wave", Images: images, Params: map[string]any{"duration": "5s", "seed": 3, "cfg_scale": 0.5}},
			map[string]any{"prompt": "wave", "image_url": images[0], "duration": "5", "seed": 3, "cfg_scale": 0.5},
			nil,
		},
		"another image model with references": {
			"fal-ai/flux-2-pro/edit",
			Call{Task: EditImage, Prompt: "x", Images: images, Params: map[string]any{"count": 3, "negative_prompt": "blur"}},
			map[string]any{"prompt": "x", "image_urls": images, "num_images": 3, "negative_prompt": "blur"},
			nil,
		},
		"another speech model": {
			"fal-ai/elevenlabs/tts/multilingual-v2",
			Call{Task: TextToSpeech, Text: "hi"},
			map[string]any{"text": "hi"},
			nil,
		},
	}

	for name, c := range cases {
		got, ignored, err := ModelInput(c.model, c.call)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: input = %#v\nwant %#v", name, got, c.want)
		}
		if !reflect.DeepEqual(ignored, c.wantIgnored) {
			t.Errorf("%s: ignored = %v, want %v", name, ignored, c.wantIgnored)
		}
	}
}

func TestModelInputRefusesWhatAModelCannotDo(t *testing.T) {
	cases := map[string]struct {
		model string
		call  Call
		want  string
	}{
		"too long":        {"bytedance/seedance-2.5/image-to-video", Call{Task: ImageToVideo, Images: []string{"u"}, Params: map[string]any{"duration": "45s"}}, "whole seconds from 4 to 30"},
		"half seconds":    {"bytedance/seedance-2.5/text-to-video", Call{Task: TextToVideo, Params: map[string]any{"duration": 6.5}}, "whole seconds"},
		"not a duration":  {"fal-ai/kling-video/v3/pro/image-to-video", Call{Task: ImageToVideo, Images: []string{"u"}, Params: map[string]any{"duration": "long"}}, "number of seconds"},
		"too many images": {"fal-ai/nano-banana-2", Call{Task: TextToImage, Params: map[string]any{"count": 8}}, "1 to 4 images"},
		"no image":        {"bytedance/seedance-2.5/image-to-video", Call{Task: ImageToVideo}, "needs an image"},
		"no text":         {"fal-ai/minimax/speech-02-hd", Call{Task: TextToSpeech}, "needs text"},
	}
	for name, c := range cases {
		_, _, err := ModelInput(c.model, c.call)
		if err == nil || codeOf(err) != CodeInvalidInput || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want invalid_input with %q", name, err, c.want)
		}
	}
}

func TestSeconds(t *testing.T) {
	for value, want := range map[any]float64{"6s": 6, "6": 6, 6: 6, 6.5: 6.5, " 10s": 10} {
		if got, err := Seconds(value); err != nil || got != want {
			t.Errorf("Seconds(%#v) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []any{"", "0s", "-3", "soon", true} {
		if _, err := Seconds(value); err == nil {
			t.Errorf("Seconds(%#v) is not an error", value)
		}
	}
}

func asError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

func codeOf(err error) string {
	if e, ok := asError(err); ok {
		return e.Code
	}
	return ""
}
