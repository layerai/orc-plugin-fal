package fal

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// AnnotationModel names the fal endpoint an asset uses, overriding the
// route's model and the plugin's default.
const AnnotationModel = "fal.ai/model"

// Task is what a request asks a model to do, from its recipe and inputs.
type Task string

// Tasks.
const (
	TextToImage  Task = "text-to-image"
	EditImage    Task = "image-edit"
	TextToVideo  Task = "text-to-video"
	ImageToVideo Task = "image-to-video"
	TextToSpeech Task = "text-to-speech"
)

// Defaults are the endpoints the plugin uses when neither the asset's
// annotation nor the route names one. Each was checked against its schema at
// https://fal.ai/models/<endpoint-id>/llms.txt.
var Defaults = map[Task]string{
	TextToImage:  "fal-ai/nano-banana-2",
	EditImage:    "fal-ai/nano-banana-2/edit",
	TextToVideo:  "bytedance/seedance-2.5/text-to-video",
	ImageToVideo: "bytedance/seedance-2.5/image-to-video",
	TextToSpeech: "fal-ai/minimax/speech-02-hd",
}

// TaskFor picks the task from the recipe's modality (image.key_art is an
// image) and whether the asset has images to start from.
func TaskFor(recipe string, hasImages bool) (Task, error) {
	modality, _, _ := strings.Cut(recipe, ".")
	switch modality {
	case "image":
		if hasImages {
			return EditImage, nil
		}
		return TextToImage, nil
	case "video":
		if hasImages {
			return ImageToVideo, nil
		}
		return TextToVideo, nil
	case "audio":
		return TextToSpeech, nil
	}

	return "", errorf(CodeInvalidInput, "recipe %s: this plugin builds image.*, video.* and audio.* recipes", recipe)
}

// ChooseModel picks the endpoint: the asset's fal.ai/model annotation, then
// the route's model, then the default for the task. It returns where the
// choice came from, for the log.
func ChooseModel(req Request, task Task) (model, from string) {
	if m := strings.TrimSpace(req.Annotations[AnnotationModel]); m != "" {
		return m, "the " + AnnotationModel + " annotation"
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		return m, "the route"
	}

	return Defaults[task], "the default for " + string(task)
}

// Call is what a model's input is made from: the composed prompt, a copy's
// text, the URLs of the input images in order, the asset's params and axes.
type Call struct {
	Task   Task
	Prompt string
	Text   string
	Images []string
	Params map[string]any
	Axes   map[string]string
}

// commonParams are the params orc projects share across generators. Every
// other param goes to the model as it is.
var commonParams = []string{"aspect_ratio", "duration", "seed", "negative_prompt", "count"}

// adapter builds a known model's input from a call, returning the common
// params the model has no field for.
type adapter func(c Call, in map[string]any) (ignored []string, err error)

// adapters are the models whose input schema the plugin knows.
var adapters = map[string]adapter{
	"fal-ai/nano-banana-2":                     nanoBanana(false),
	"fal-ai/nano-banana-2/edit":                nanoBanana(true),
	"bytedance/seedance-2.5/text-to-video":     seedance(false),
	"bytedance/seedance-2.5/image-to-video":    seedance(true),
	"bytedance/seedance-2.5/us/text-to-video":  seedance(false),
	"bytedance/seedance-2.5/us/image-to-video": seedance(true),
	"fal-ai/minimax/speech-02-hd":              minimaxSpeech,
}

// ModelInput builds the JSON input for a model. A known model gets the common
// params in its own fields and formats; any other gets them under their
// common names, with the prompt and images in the fields most fal models
// use. The asset's other params go through unchanged, after everything else,
// so a project can always set a field itself.
func ModelInput(model string, c Call) (in map[string]any, ignored []string, err error) {
	in = map[string]any{}

	if a, ok := adapters[model]; ok {
		ignored, err = a(c, in)
	} else {
		err = generic(c, in)
	}
	if err != nil {
		return nil, nil, err
	}

	for key, value := range c.Params {
		if !slices.Contains(commonParams, key) {
			in[key] = value
		}
	}

	slices.Sort(ignored)
	return in, ignored, nil
}

// Models lists the defaults, for describe.
func Models() map[string][]string {
	return map[string][]string{
		"image.*": {Defaults[TextToImage], Defaults[EditImage]},
		"video.*": {Defaults[TextToVideo], Defaults[ImageToVideo]},
		"audio.*": {Defaults[TextToSpeech]},
	}
}

// ---- Known models ----

// nanoBanana is Google's Nano Banana 2: num_images 1 to 4, and up to 14
// reference images for the edit endpoint.
func nanoBanana(edit bool) adapter {
	return func(c Call, in map[string]any) ([]string, error) {
		in["prompt"] = c.Prompt
		if edit {
			images := c.Images
			if len(images) > 14 {
				images = images[:14]
			}
			in["image_urls"] = images
		}

		var ignored []string
		for key, value := range commonOnly(c.Params) {
			switch key {
			case "aspect_ratio":
				in["aspect_ratio"] = fmt.Sprint(value)
			case "seed":
				seed, err := integer(key, value)
				if err != nil {
					return nil, err
				}
				in["seed"] = seed
			case "count":
				n, err := integer(key, value)
				if err != nil {
					return nil, err
				}
				if n < 1 || n > 4 {
					return nil, errorf(CodeInvalidInput, "count %d: Nano Banana 2 makes 1 to 4 images", n)
				}
				in["num_images"] = n
			default:
				ignored = append(ignored, key)
			}
		}

		return ignored, nil
	}
}

// seedance is ByteDance's Seedance 2.5: duration "4" to "30" seconds as a
// string, an aspect ratio for text to video only, and no seed.
func seedance(fromImage bool) adapter {
	return func(c Call, in map[string]any) ([]string, error) {
		if c.Prompt != "" || !fromImage {
			in["prompt"] = c.Prompt
		}
		if fromImage {
			if len(c.Images) == 0 {
				return nil, errorf(CodeInvalidInput, "image to video needs an image: add the asset to start from to the asset's from")
			}
			in["image_url"] = c.Images[0]
		}

		var ignored []string
		for key, value := range commonOnly(c.Params) {
			switch {
			case key == "duration":
				seconds, err := Seconds(value)
				if err != nil {
					return nil, err
				}
				if seconds != math.Trunc(seconds) || seconds < 4 || seconds > 30 {
					return nil, errorf(CodeInvalidInput, "duration %v: Seedance 2.5 makes whole seconds from 4 to 30", value)
				}
				in["duration"] = strconv.Itoa(int(seconds))
			case key == "aspect_ratio" && !fromImage:
				in["aspect_ratio"] = fmt.Sprint(value)
			default:
				// Image to video takes the image's aspect ratio.
				ignored = append(ignored, key)
			}
		}

		return ignored, nil
	}
}

// minimaxSpeech is MiniMax Speech 02 HD. It returns hex unless asked for a
// URL, and reads better with the language named.
func minimaxSpeech(c Call, in map[string]any) ([]string, error) {
	text := c.Text
	if text == "" {
		text = c.Prompt
	}
	if text == "" {
		return nil, errorf(CodeInvalidInput, "text to speech needs text: set the asset's text to a copy")
	}

	in["text"] = text
	in["output_format"] = "url"
	in["language_boost"] = languageBoost(c.Axes["locale"])

	return slices.Sorted(maps.Keys(commonOnly(c.Params))), nil
}

// languages maps locale languages to MiniMax's language_boost values.
var languages = map[string]string{
	"ar": "Arabic", "bg": "Bulgarian", "ca": "Catalan", "cs": "Czech", "da": "Danish", "de": "German",
	"el": "Greek", "en": "English", "es": "Spanish", "fi": "Finnish", "fr": "French", "he": "Hebrew",
	"hi": "Hindi", "hr": "Croatian", "hu": "Hungarian", "id": "Indonesian", "it": "Italian",
	"ja": "Japanese", "ko": "Korean", "ms": "Malay", "nb": "Norwegian", "nl": "Dutch", "nn": "Nynorsk",
	"no": "Norwegian", "pl": "Polish", "pt": "Portuguese", "ro": "Romanian", "ru": "Russian",
	"sk": "Slovak", "sl": "Slovenian", "sv": "Swedish", "th": "Thai", "tr": "Turkish",
	"uk": "Ukrainian", "vi": "Vietnamese", "zh": "Chinese", "af": "Afrikaans",
}

func languageBoost(locale string) string {
	language, _, _ := strings.Cut(strings.ToLower(locale), "-")
	language, _, _ = strings.Cut(language, "_")
	if name, ok := languages[language]; ok {
		return name
	}

	return "auto"
}

// ---- Any other model ----

func generic(c Call, in map[string]any) error {
	if c.Prompt != "" {
		in["prompt"] = c.Prompt
	}
	switch c.Task {
	case EditImage:
		in["image_urls"] = c.Images
	case ImageToVideo:
		in["image_url"] = c.Images[0]
	case TextToSpeech:
		text := c.Text
		if text == "" {
			text = c.Prompt
		}
		in["text"] = text
	}

	for key, value := range commonOnly(c.Params) {
		switch key {
		case "duration":
			seconds, err := Seconds(value)
			if err != nil {
				return err
			}
			in["duration"] = strconv.FormatFloat(seconds, 'f', -1, 64)
		case "count":
			n, err := integer(key, value)
			if err != nil {
				return err
			}
			in["num_images"] = n
		default:
			in[key] = value
		}
	}

	return nil
}

// ---- Values ----

func commonOnly(params map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range commonParams {
		if value, ok := params[key]; ok {
			out[key] = value
		}
	}

	return out
}

// Seconds reads a duration param: 6, 6.5, "6", or "6s".
func Seconds(value any) (float64, error) {
	switch v := value.(type) {
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case float64:
		return v, nil
	case string:
		seconds, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "s"), 64)
		if err == nil && seconds > 0 {
			return seconds, nil
		}
	}

	return 0, errorf(CodeInvalidInput, "duration %v must be a number of seconds, like 6s", value)
}

func integer(key string, value any) (int, error) {
	switch v := value.(type) {
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case float64:
		if v == math.Trunc(v) {
			return int(v), nil
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n, nil
		}
	}

	return 0, errorf(CodeInvalidInput, "%s %v must be a whole number", key, value)
}
