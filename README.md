# kubectl-cwide

**The Kubernetes columns you need, without memorizing JSONPath.**

A [Krew](https://krew.sigs.k8s.io/) plugin that turns reusable YAML or Go templates
into custom `kubectl get` tables — for built-in resources and CRDs.

[Quick start](#quick-start) · [Demos](#see-it-in-action) · [Documentation](#documentation)

## Why cwide?

- **Your own views:** save useful columns once, then reuse them with `get -t <name>`.
- **Faster diagnosis:** filter, sort, and export rendered rows as CSV or template-driven JSON/YAML.
- **Resource relationships:** follow Deployment → ReplicaSet → Pod trees, or walk back to an owner.
- **Team sharing:** import/export templates through Git or synchronize them through ConfigMaps.
- **Less typing:** define aliases for long resource names and reuse them across kubectl verbs.

## Quick start

You need `kubectl`, a working kubeconfig, and [Krew installed](https://krew.sigs.k8s.io/docs/user-guide/setup/install/).
The examples below use a POSIX shell; [other installation options and onboarding tips](docs/quick-start.md)
are in the quick-start guide.

### 1. Install

```sh
kubectl krew install cwide
kubectl cwide --help
```

### 2. Generate templates for your cluster

```sh
kubectl cwide init --template-path "$HOME/.kubectl-cwide/templates"
kubectl cwide get pod
```

`init` discovers built-in resources and CRDs, creates default YAML templates, and
saves the template path in `~/.kubectl-cwide/config.yaml` on first use. It needs
permission to list CRDs. Default templates match the standard kubectl columns.
No CRD access? Use the [bundled-template route](docs/quick-start.md#without-crd-discovery-permission) instead.

### 3. Try a useful custom view

```sh
mkdir -p "$HOME/.kubectl-cwide/templates/pod--v1"
kubectl cwide template scaffold pod --from restart-reason \
  > "$HOME/.kubectl-cwide/templates/pod--v1/restart-reason.yaml"
kubectl cwide get pod -t restart-reason
```

Now see restart counts, the last termination reason, and exit codes in one table.
To customize it: `kubectl cwide template edit -r pod -t restart-reason`.

> Already initialized with another directory? Use that path for the file above,
> or pass `--template-path` explicitly. `init` preserves an existing config file.

## See it in action

The outputs below are illustrative; names and values depend on your cluster.
The restart recipe reads the first container's status.

### Find the pod that keeps restarting

After creating the recipe in the quick start:

```sh
kubectl cwide get pod -t restart-reason \
  -c NAME,RESTARTS,LAST_REASON,LAST_EXIT --filter='RESTARTS!=0' --sort-by=RESTARTS
```

```text
NAME                       RESTARTS   LAST_REASON   LAST_EXIT
payments-7b9f4d6c8-x2k9m    3          Error         1
worker-6c8d5b7f9-q4n2p      12         OOMKilled     137
```

Want a spreadsheet? Append `-o csv` — no manual table parsing.

### Follow an application down to its pods

Replace `web` with a Deployment in your current namespace:

```sh
kubectl cwide tree deployment/web \
  --related=replicasets:ownerRef --related=pods:ownerRef:replicasets
```

```text
Deployment/web  2/2  2d
└── ReplicaSet/web-7b9f4d6c8  2/2  2d
    ├── Pod/web-7b9f4d6c8-h5m2k  Running  2d
    └── Pod/web-7b9f4d6c8-v8q4n  Running  2d
```

Start from a pod instead: `kubectl cwide tree pod/<pod-name> --reverse`.

### Share the same views with your team

```sh
# Download community templates (overwrites same-name local templates)
kubectl cwide template import

# Publish your local views to a repository you can push to
kubectl cwide template export --repo https://github.com/YOUR-ORG/templates
```

Import defaults to [kubectl-cwide-templates](https://github.com/reborn1867/kubectl-cwide-templates).
Both commands require Git; export requires Git author configuration and write
access to the repository. [Sharing details and overwrite rules →](docs/guide.md#import-and-export-templates-with-git)

## Documentation

Keep this page handy for onboarding; use the [full documentation index](docs/README.md)
for the details.

| I want to… | Read |
|---|---|
| Install, run my first view, or troubleshoot setup | [Quick-start guide](docs/quick-start.md) |
| Write YAML, JSONPath, or Go templates | [Template formats](docs/guide.md#template-formats) |
| Copy practical recipes for pods, PVCs, nodes, and more | [Cookbook](docs/cookbook.md) |
| Pick columns, filter, sort, or export rows | [Output guide](docs/guide.md#get-column-selection-output-formats-sort-and-filter) |
| Share templates via Git, ConfigMaps, or marketplace | [Git](docs/guide.md#import-and-export-templates-with-git) · [ConfigMaps](docs/guide.md#configmap-sync) · [Marketplace](docs/guide.md#marketplace) |
| Explore resource relationships | [Trees](docs/guide.md#resource-tree) |
| Configure defaults, aliases, and shell completion | [Configuration](docs/guide.md#configuration) · [Aliases](docs/guide.md#resource-aliases) · [Completion](docs/guide.md#shell-completion) |
| Move from kubectl-custom-cols | [Migration guide](docs/migration-from-custom-cols.md) |

For command flags, run `kubectl cwide <command> --help`.
For release history, see [GitHub Releases](https://github.com/reborn1867/kubectl-cwide/releases).

## Acknowledgments

Inspired by [kubectl-custom-cols](https://github.com/webofmars/kubectl-custom-cols).
Built on Kubernetes CLI libraries and Go templates. [MIT licensed](LICENSE).
