# Contributing to the ORC plugin for fal.ai

This repository follows the [ORC contributing guide](https://github.com/layerai/orc/blob/main/CONTRIBUTING.md):
the same Code of Conduct, pull request process and [DCO](https://developercertificate.org/) sign-off
(`git commit -s`). What is specific here:

- The plugin is a thin client of fal's queue and storage APIs. It knows the input schema of its
  default models only, so it can translate orc's common params for them; any other model gets the
  prompt, its input files and the asset's params as they are.
- When you change a default model, check its schema at `https://fal.ai/models/<endpoint-id>/llms.txt`
  and update the adapter and the README's table with it.
- Never commit API keys or test accounts. The end-to-end tests run against a local fake of fal.
- Problems with fal itself go to fal support; problems with this plugin go to this repository's
  issues.

## License

By contributing, you agree that your contributions are licensed under the [Apache License 2.0](LICENSE).
