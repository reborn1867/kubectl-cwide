# Quick-start guide

[← Project overview](../README.md) · [Documentation index](README.md)

This guide takes you from installation to your first reusable custom view.
The shell examples use Bash/sh. Reading resources requires a working kubeconfig
and permission to list the resources you want to inspect.

## Install

With [Krew](https://krew.sigs.k8s.io/docs/user-guide/setup/install/):

```sh
kubectl krew update
kubectl krew install cwide
kubectl cwide --help
```

Already installed? Use `kubectl krew upgrade cwide`.

Without Krew, download the archive for your OS/architecture from
[GitHub Releases](https://github.com/reborn1867/kubectl-cwide/releases), extract it,
and put `kubectl-cwide` (or `kubectl-cwide.exe` on Windows) in your `PATH`.
On Linux/macOS, make the binary executable with `chmod +x kubectl-cwide`.

To build from source, install Go 1.24 or newer, then:

```sh
git clone https://github.com/reborn1867/kubectl-cwide.git
cd kubectl-cwide
go build -o kubectl-cwide ./cmd
# Move kubectl-cwide into a directory on your PATH
```

## Initialize your template directory

Check the cluster you intend to read:

```sh
kubectl config current-context
kubectl get pods
```

Then generate default templates:

```sh
kubectl cwide init --template-path "$HOME/.kubectl-cwide/templates"
kubectl cwide get pod
kubectl cwide template list -r pod
```

`init` requires permission to list CRDs and discover API resources. It writes
templates for built-in resources and CRDs and creates
`~/.kubectl-cwide/config.yaml` on first use. Existing templates and an existing
config file are preserved; if you already configured another path, use it for
the following examples or supply `--template-path` explicitly.

The generated `default` templates use the standard (non-wide) kubectl columns.
Use singular resource names such as `pod` and `deployment` for template management.

## Create your first custom view

Use a bundled recipe — no network access needed to generate it:

```sh
mkdir -p "$HOME/.kubectl-cwide/templates/pod--v1"
kubectl cwide template scaffold pod --from restart-reason \
  > "$HOME/.kubectl-cwide/templates/pod--v1/restart-reason.yaml"
kubectl cwide template lint "$HOME/.kubectl-cwide/templates/pod--v1/restart-reason.yaml"
kubectl cwide get pod -t restart-reason
```

This recipe displays the first container's restart count, last termination reason,
and exit code. It does not alter your Kubernetes resources. The redirection
replaces a local `restart-reason.yaml` file if one already exists.

Focus on restarted pods:

```sh
kubectl cwide get pod -t restart-reason \
  -c NAME,RESTARTS,LAST_REASON,LAST_EXIT --filter='RESTARTS!=0' --sort-by=RESTARTS
```

For another namespace, add `-n <namespace>`; for all namespaces, add `-A`.
Edit the view with `kubectl cwide template edit -r pod -t restart-reason`.
The editor comes from `EDITOR` (defaults to `vi`). See all bundled recipes with
`kubectl cwide template scaffold --list`.

## Without CRD discovery permission

Skip `init` and create a bundled template directly. This route does not need a
config file, Git, or network access to generate the recipe:

```sh
mkdir -p "$HOME/.kubectl-cwide/templates/pod--v1"
kubectl cwide template scaffold pod --from restart-reason \
  > "$HOME/.kubectl-cwide/templates/pod--v1/restart-reason.yaml"
kubectl cwide get pod -t restart-reason \
  --template-path "$HOME/.kubectl-cwide/templates"
```

Reading pods still requires cluster access. Continue supplying `--template-path`
until you configure a template path. To download community templates instead,
install Git and run `kubectl cwide template import --template-path <directory>`;
this overwrites same-name local templates. [Git sharing details](guide.md#import-and-export-templates-with-git).

## Troubleshooting

| Symptom | What to check |
|---|---|
| `kubectl` cannot find `cwide` | Add Krew's `bin` directory (or your extracted binary's directory) to `PATH`, then open a new terminal. |
| `init` cannot list CRDs | Ask for the appropriate read permission, or use the bundled-template route above. |
| Config or template path cannot be found | Run `init` on first use, or pass `--template-path` explicitly. |
| Named template is missing | Run `kubectl cwide template list -r pod`; check the resource directory and `-t` name. |
| No resources are shown | Check your current context and namespace; try `-A` if you have permission to read all namespaces. |
| A requested column is unavailable | Column names must match the selected template's headers; use the restart recipe for `LAST_REASON` and `LAST_EXIT`. |

## Next steps

- [See the README demos](../README.md#see-it-in-action).
- [Copy more cookbook recipes](cookbook.md).
- [Learn YAML and Go template formats](guide.md#template-formats).
- [Browse the full documentation index](README.md).
