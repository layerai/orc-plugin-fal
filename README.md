# ORC plugin for fal.ai

The [fal.ai](https://fal.ai) plugin for [ORC](https://github.com/layerai/orc), the Open Runtime
for Creatives. It builds a project's image, video and audio assets with any model on fal, through
fal's queue API, paid from your fal credits.

> Status: early. The plugin is a generator; it needs an orc release with asset annotations.

## Use it

```yaml
# project.yaml
plugins:
  fal: { source: layerai/orc-plugin-fal, version: "~> 0.1" }
routes:
  generate:
    "*": fal
```

```sh
export ORC_CREDENTIAL_FAL=...   # an API key from https://fal.ai/dashboard/keys
orc init      # installs the plugin and shows what it asks for
orc build
```

`orc init` asks you to approve what the plugin may do:
- **Hosts:** `queue.fal.run` (submitting, polling and fetching results), `rest.fal.ai` (starting
  uploads), and `fal.media` and `*.fal.media` (fal's CDN, which takes uploads at signed URLs and
  serves what the models make).
- **Credential:** `fal`, your API key, sent as `Authorization: Key <key>`.

orc adds the key to the plugin's requests to fal's queue and REST API itself. The plugin never sees
it, and it is never sent to the CDN.

## Which model builds an asset

Highest first:

1. The asset's `fal.ai/model` annotation, a fal endpoint ID used as is:

   ```yaml
   version: orc/v1
   kind: Asset
   name: hero_clip
   recipe: video.image_to_video
   from: asset.key_art
   duration: 6s
   annotations:
     fal.ai/model: bytedance/seedance-2.5/us/image-to-video
   ```

2. The model the project's route names for the recipe:

   ```yaml
   routes:
     generate:
       "*": fal
       "image.*": { plugin: fal, model: fal-ai/flux-2-pro }
   ```

3. The plugin's default for what the asset asks for, from its recipe and whether it has images to
   start from (an upstream asset's output, a material's images, an entity's views or references):

| Asks for | Default | Schema |
| --- | --- | --- |
| `image.*` with no images | `fal-ai/nano-banana-2` | [llms.txt](https://fal.ai/models/fal-ai/nano-banana-2/llms.txt) |
| `image.*` with images | `fal-ai/nano-banana-2/edit` | [llms.txt](https://fal.ai/models/fal-ai/nano-banana-2/edit/llms.txt) |
| `video.*` with no images | `bytedance/seedance-2.5/text-to-video` | [llms.txt](https://fal.ai/models/bytedance/seedance-2.5/text-to-video/llms.txt) |
| `video.*` with an image | `bytedance/seedance-2.5/image-to-video` | [llms.txt](https://fal.ai/models/bytedance/seedance-2.5/image-to-video/llms.txt) |
| `audio.*` | `fal-ai/minimax/speech-02-hd` | [llms.txt](https://fal.ai/models/fal-ai/minimax/speech-02-hd/llms.txt) |

Only the `fal.ai/model` annotation reaches this plugin and counts toward the asset's hash, so an
asset can also carry annotations for other generators, and changing them rebuilds nothing here.

## What it sends

| ORC | fal |
| --- | --- |
| `prompt`, plus the prompts of the entities it uses and a brand's palette | `prompt` |
| An asset's copy (`text: copy.tagline`), in the asset's locale | `text`, for speech |
| Images to start from, upstream outputs first | Uploaded to fal's CDN, then `image_urls` for images (up to 14 for Nano Banana 2) or `image_url` for video |
| `aspect_ratio`, `duration: 6s`, `seed`, `negative_prompt`, `count` | The model's own fields and formats for the defaults and the US Seedance 2.5 endpoints: `num_images`, `duration: "6"` and so on. A field the model lacks is skipped with a warning. Other models get `aspect_ratio`, `duration: "6"`, `seed`, `negative_prompt` and `num_images` |
| The `locale` axis, for MiniMax speech | `language_boost`, such as `German` for `de` |
| Any other params | Passed as model fields as they are, after everything else, so a param can set any field |

A value a default model cannot take, such as a 45-second Seedance clip, fails the asset before
anything is submitted. Each uploaded file is reported to orc, which passes its URL back with later
requests: a file is uploaded again only after a day.

## Jobs and errors

Each asset is one queue request. orc records the request before polling it, so an interrupted
`orc build` resumes it instead of paying twice. A request that fails on fal ends its job, and the
next `orc build` submits it again. Validation errors name the field fal refused; content policy
refusals and failed requests are reported as `rejected`; a rate limit or an unavailable service is
retried.

## Develop

```sh
go test ./...                       # unit tests, and the end-to-end tests against a fake of fal
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
```

The end-to-end tests build the plugin with `-tags orctest`, which adds `127.0.0.1` and
`localhost` to its hosts and reads the fake's URLs from `config.test_queue_url` and
`config.test_rest_url`. Release builds have neither.

The plugin needs an orc that reads asset annotations, which no release has yet: until one does,
build orc from `main`. `go.mod` pins the end-to-end tests' orc to a commit on `main`.

## License

[Apache License 2.0](LICENSE).
