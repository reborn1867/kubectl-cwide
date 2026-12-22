# Documentation index

[← Project overview](../README.md)

New here? Start with the [quick-start guide](quick-start.md), then try a
[cookbook recipe](cookbook.md). The [user guide](guide.md) preserves the detailed
examples and reference material previously in the main README.

## Getting started

- [Installation and first custom view](quick-start.md)
- [Setup troubleshooting](quick-start.md#troubleshooting)
- [Migration from kubectl-custom-cols](migration-from-custom-cols.md)

## Templates

- [YAML and classic .tpl formats](guide.md#template-formats)
- [Go templates in YAML](guide.md#using-go-templates-in-yaml)
- [Default Kubernetes printer columns](guide.md#customization-on-default-kubernetes-objects)
- [Editing templates](guide.md#editing-templates)
- [Linting and bundled scaffolds](guide.md#template-lint-and-template-scaffold)
- [Shared helper templates](guide.md#template-inheritance-via-_shared)
- [Template functions and live probe checks](guide.md#template-functions)
- [Formatting, colors, and safe access helpers](guide.md#formatting-and-safe-access-functions)
- [Cookbook: practical templates](cookbook.md)

## Viewing resources

- [Column selection, output formats, sorting, and filtering](guide.md#get-column-selection-output-formats-sort-and-filter)
- [Displaying labels and annotations](guide.md#metadata-columns)
- [Resource trees and relationship rules](guide.md#resource-tree)
- [Tree depth limits, cycle detection, and reverse walks](guide.md#tree-bounded-depth-cycle-detection-and-reverse-walks)

## Sharing and configuration

- [Git template import/export](guide.md#import-and-export-templates-with-git)
- [ConfigMap push/sync](guide.md#configmap-sync)
- [Marketplace browsing and installation](guide.md#marketplace)
- [Marketplace version pinning](guide.md#marketplace-version-pinning)
- [Configuration file](guide.md#configuration)
- [Context and namespace template defaults](guide.md#per-context-and-per-namespace-default-template)
- [Resource aliases](guide.md#resource-aliases)
- [Alias groups and ConfigMap sync](guide.md#alias-groups-and-cluster-scoped-sync)
- [Aliases across passthrough kubectl verbs](guide.md#passthrough-verbs--aliases-across-the-full-kubectl-surface)
- [Shell completion](guide.md#shell-completion)
- [Color and cancellation](guide.md#color-and-ctrl-c)

## Project information

- [Releases](https://github.com/reborn1867/kubectl-cwide/releases)
- [Roadmap](../ROADMAP.md)
- [License](../LICENSE)

For the flags supported by your installed version:

```sh
kubectl cwide --help
kubectl cwide get --help
kubectl cwide template --help
```
