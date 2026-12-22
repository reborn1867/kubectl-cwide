package get

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kubectl-cwide/pkg/clients"
	"github.com/kubectl-cwide/pkg/cmd/completions"
	"github.com/kubectl-cwide/pkg/utils"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/duration"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/cli-runtime/pkg/printers"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/rest"
	watchtools "k8s.io/client-go/tools/watch"
	"k8s.io/utils/ptr"

	cmdutil "k8s.io/kubectl/pkg/cmd/util"
	"k8s.io/kubectl/pkg/scheme"
	"k8s.io/kubectl/pkg/util/i18n"
	"k8s.io/kubectl/pkg/util/interrupt"
)

type GetOptions struct {
	Raw       string
	Watch     bool
	WatchOnly bool
	ChunkSize int64

	OutputWatchEvents bool

	LabelSelector     string
	FieldSelector     string
	AllNamespaces     bool
	Namespace         string
	ExplicitNamespace bool
	Subresource       string
	SortBy            string
	resource.FilenameOptions

	ServerPrint bool

	NoHeaders      bool
	IgnoreNotFound bool

	genericiooptions.IOStreams

	Template          string
	Context           string
	TemplateRootPath  string
	EnableCustomTable bool
	Columns           []string
	Output            string
	SortColumn        string
	FilterExprs       []string
	// ShowLabels appends a LABELS column; ShowAnnotations an ANNOTATIONS column
	// (kubectl-style --show-labels / --show-annotations).
	ShowLabels      bool
	ShowAnnotations bool

	factory cmdutil.Factory
	args    []string
	// aliasName is the raw first-token the user typed before ResolveAlias
	// rewrote it. Used to look up template bindings created by
	// `alias set --template=... / --resource-template=...`.
	aliasName string
	// templateFlagChanged captures whether the user explicitly passed
	// -t/--template. When true, alias-bound templates are not applied so
	// the flag remains authoritative.
	templateFlagChanged bool
}

// NewGetOptions returns a GetOptions with default chunk size 500.
func NewGetOptions(streams genericiooptions.IOStreams) *GetOptions {
	return &GetOptions{
		IOStreams:   streams,
		ChunkSize:  cmdutil.DefaultChunkSize,
		ServerPrint: true,
	}
}

// noResourcesMessage builds the "nothing found" message. It must not claim a
// namespace scope when the query wasn't namespaced: under --all-namespaces the
// search spans the cluster, and cluster-scoped kinds (nodes, clusterroles, …)
// have no namespace at all. In those cases match `kubectl`'s plain
// "No resources found"; only mention a namespace for a genuinely namespaced,
// single-namespace query.
func (o *GetOptions) noResourcesMessage() string {
	if o.AllNamespaces || o.Namespace == "" || anyClusterScoped(o.factory, o.args) {
		return "No resources found."
	}
	return fmt.Sprintf("No resources found in %s namespace.", o.Namespace)
}

// resolveTemplatePrinter finds the template file (.yaml first, then .tpl) and creates the appropriate printer.
// Shared helpers under <rootPath>/_shared/*.tpl are concatenated at the top of .tpl template bodies before parsing,
// and merged into the `helpers` field of .yaml templates.
func resolveTemplatePrinter(rootPath, crdTemplateDir, templateName string, decoder runtime.Decoder, restConfig *rest.Config) (*CustomColumnsPrinter, error) {
	dir := filepath.Join(rootPath, crdTemplateDir)
	sharedHelpers, _ := loadSharedHelpers(rootPath)

	// Try .yaml first
	yamlPath := filepath.Join(dir, templateName+".yaml")
	if data, err := os.ReadFile(yamlPath); err == nil {
		if sharedHelpers != "" {
			data = injectYAMLHelpers(data, sharedHelpers)
		}
		return NewCustomColumnsPrinterFromYAML(data, decoder, restConfig)
	}

	// Fall back to .tpl
	tplPath := filepath.Join(dir, templateName+".tpl")
	data, err := os.ReadFile(tplPath)
	if err != nil {
		return nil, templateNotFoundError(templateName, dir)
	}

	if sharedHelpers != "" {
		data = append([]byte(sharedHelpers+"\n"), data...)
	}
	return NewCustomColumnsPrinterFromTemplate(strings.NewReader(string(data)), decoder, restConfig)
}

// templateNotFoundError builds an error for a missing template that also
// lists the templates actually installed for this resource, so the user
// sees "you typed abc; available: default, wide" instead of having to run
// a separate `template list` to figure out what's there.
func templateNotFoundError(templateName, dir string) error {
	available := listInstalledTemplates(dir)
	if len(available) == 0 {
		return fmt.Errorf("template %q not found — no templates installed in %s (run 'kubectl cwide init' or 'kubectl cwide template scaffold')",
			templateName, dir)
	}
	return fmt.Errorf("template %q not found in %s; available: %s",
		templateName, dir, strings.Join(available, ", "))
}

// listInstalledTemplates returns the basenames (without extension) of every
// .yaml/.tpl template installed in dir, sorted and deduplicated. A .yaml and
// a .tpl with the same basename collapse to one entry — resolveTemplatePrinter
// tries .yaml first, so that reflects the effective set.
func listInstalledTemplates(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".yaml"):
			seen[strings.TrimSuffix(name, ".yaml")] = struct{}{}
		case strings.HasSuffix(name, ".yml"):
			seen[strings.TrimSuffix(name, ".yml")] = struct{}{}
		case strings.HasSuffix(name, ".tpl"):
			seen[strings.TrimSuffix(name, ".tpl")] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sortStrings(out)
	return out
}

// sortStrings is a tiny wrapper so callers don't need to import sort just
// for this — keeps this helper file's import footprint stable.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

// loadSharedHelpers concatenates every *.tpl file under <rootPath>/_shared/
// so `{{ template "name" . }}` calls from templates can resolve helpers
// defined once and reused everywhere.
func loadSharedHelpers(rootPath string) (string, error) {
	sharedDir := filepath.Join(rootPath, "_shared")
	entries, err := os.ReadDir(sharedDir)
	if err != nil {
		return "", err // no shared/ dir is fine, caller ignores the error
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasSuffix(e.Name(), ".tpl") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(sharedDir, e.Name()))
		if err != nil {
			continue
		}
		b.Write(data)
		b.WriteString("\n")
	}
	return b.String(), nil
}

// injectYAMLHelpers appends sharedHelpers to the YAML template's `helpers`
// field. If the field does not exist, it's created.
func injectYAMLHelpers(data []byte, sharedHelpers string) []byte {
	// Cheap textual merge: if the file already has a `helpers: |` block,
	// leave that alone (the YAML parser can only handle one). Otherwise
	// prepend a new one.
	if strings.Contains(string(data), "\nhelpers:") || strings.HasPrefix(string(data), "helpers:") {
		return data
	}
	// indent each helper line by 2 spaces for the block scalar
	indented := "  " + strings.ReplaceAll(sharedHelpers, "\n", "\n  ")
	block := "helpers: |\n" + indented + "\n"
	return append([]byte(block), data...)
}

// Complete resolves flags and sets up the factory.
func (o *GetOptions) Complete(cmd *cobra.Command, args []string) error {
	// Capture the raw first token BEFORE alias resolution so template
	// binding lookups can find the alias entry that was used.
	if len(args) > 0 {
		head, _, _ := strings.Cut(args[0], "/")
		o.aliasName = strings.ToLower(head)
	}
	o.args = utils.ResolveAlias(args)

	rootPath, err := utils.ResolveTemplatePath(cmd)
	if err != nil {
		return fmt.Errorf("failed to resolve template path: %w", err)
	}
	o.TemplateRootPath = rootPath

	o.factory = clients.FactoryFromCmd(cmd, o.Context)

	if o.Namespace == "" {
		o.Namespace, o.ExplicitNamespace, err = o.factory.ToRawKubeConfigLoader().Namespace()
		if err != nil {
			return fmt.Errorf("failed to resolve namespace: %w", err)
		}
	}

	if o.AllNamespaces {
		o.ExplicitNamespace = false
	}

	o.NoHeaders = cmdutil.GetFlagBool(cmd, "no-headers")

	// If the user didn't pass --template, resolve the default. Precedence:
	// alias-bound template (from `alias set --template=...`) > per-context or
	// per-namespace default > "default".
	o.templateFlagChanged = cmd.Flag("template").Changed
	if !o.templateFlagChanged {
		if cfg, err := utils.LoadConfig(); err == nil {
			if o.aliasName != "" {
				if t := cfg.ResolveAliasTemplate(o.aliasName, ""); t != "" {
					o.Template = t
				}
			}
			if o.Template == "" || o.Template == "default" {
				o.Template = cfg.ResolveDefaultTemplate(o.Context, o.Namespace)
			}
		}
	}

	return nil
}

// Validate checks that the resolved options are consistent.
func (o *GetOptions) Validate() error {
	if o.TemplateRootPath == "" {
		return fmt.Errorf("template path is required: use --template-path or run 'init' first")
	}
	if o.WatchOnly && o.Watch {
		return fmt.Errorf("--watch and --watch-only are mutually exclusive")
	}
	return nil
}

// Run is the cobra RunE entrypoint. It calls Complete, Validate, then executes.
func (o *GetOptions) Run(cmd *cobra.Command, args []string) error {
	if err := o.Complete(cmd, args); err != nil {
		return err
	}
	if err := o.Validate(); err != nil {
		return err
	}

	if o.Watch || o.WatchOnly {
		return o.watch()
	}

	return o.list()
}

func (o *GetOptions) list() error {
	r := o.buildRequest()

	if err := r.Err(); err != nil {
		return err
	}

	infos, err := r.Infos()
	if err != nil {
		return fmt.Errorf("failed to fetch resources: %w", err)
	}

	if len(infos) == 0 {
		fmt.Fprintln(o.ErrOut, o.noResourcesMessage())
		return nil
	}

	// Native output formats (yaml, json, name, jsonpath=...) dump the raw
	// resource object like `kubectl get` and are agnostic to whether the
	// caller asked for one kind or many, so short-circuit before the
	// multi-kind branch.
	if isNativeOutput(o.Output) {
		return o.emitNative(infos)
	}

	// Multi-kind path: alias groups (e.g. `alias set core pod,svc,cm`) or
	// explicit comma lists (`get pod,svc`) mean `infos` spans several GVKs.
	// Each kind wants its own template, and users want to SEE the kind — so
	// render one block per kind with KIND and AGE columns prepended.
	if multipleGVKsRequested(infos) {
		return o.listMultiKind(infos)
	}

	printer, err := o.createPrinter(infos)
	if err != nil {
		return err
	}

	if o.Output != "" || o.SortColumn != "" || len(o.FilterExprs) > 0 {
		return o.emitStructured(printer, infos)
	}

	w := printers.GetNewTabWriter(os.Stdout)
	for _, info := range infos {
		if err := printer.PrintObj(info.Object, w); err != nil {
			return fmt.Errorf("failed to print object: %w", err)
		}
	}

	if printer.CustomTable != nil {
		printer.CustomTable.Render()
	} else {
		w.Flush()
	}

	return nil
}

// listMultiKind renders each kind's rows using its own template, with KIND
// and AGE columns prepended so the user can distinguish rows across kinds.
// Blocks are separated by a blank line, matching `kubectl get pod,svc`'s
// visual convention.
func (o *GetOptions) listMultiKind(infos []*resource.Info) error {
	// Group by GVK, preserving discovery order so `alias set core pod,svc,cm`
	// prints pods first, services second, configmaps third — matches the
	// order the user typed.
	type group struct {
		gvk   string
		infos []*resource.Info
	}
	byGVK := map[string]*group{}
	var order []string
	for _, info := range infos {
		k := info.Object.GetObjectKind().GroupVersionKind().String()
		if _, ok := byGVK[k]; !ok {
			byGVK[k] = &group{gvk: k}
			order = append(order, k)
		}
		byGVK[k].infos = append(byGVK[k].infos, info)
	}

	// Collect rendered rows per block. For structured output (json/yaml/csv,
	// sort, filter) we concatenate all rows into one flat table under a
	// unified KIND/NAMESPACE/NAME/AGE header — the per-kind template columns
	// are dropped there because they don't share a header across kinds.
	unifiedRows := [][]string{}
	unifiedHeader := []string{"KIND", "NAMESPACE", "NAME", "AGE"}
	if !o.AllNamespaces {
		unifiedHeader = []string{"KIND", "NAME", "AGE"}
	}

	structured := o.Output != "" || o.SortColumn != "" || len(o.FilterExprs) > 0
	tabw := printers.GetNewTabWriter(os.Stdout)

	for i, k := range order {
		g := byGVK[k]
		kind := g.infos[0].Object.GetObjectKind().GroupVersionKind().Kind

		if structured {
			// Emit unified rows: KIND, [NAMESPACE], NAME, AGE only.
			for _, info := range g.infos {
				accessor, err := meta.Accessor(info.Object)
				if err != nil {
					continue
				}
				age := resourceAge(accessor.GetCreationTimestamp())
				if o.AllNamespaces {
					unifiedRows = append(unifiedRows, []string{kind, accessor.GetNamespace(), accessor.GetName(), age})
				} else {
					unifiedRows = append(unifiedRows, []string{kind, accessor.GetName(), age})
				}
			}
			continue
		}

		// Per-kind block for the human table path.
		printer, err := o.createPrinter(g.infos)
		if err != nil {
			return fmt.Errorf("build printer for %s: %w", kind, err)
		}

		// Capture the printer's rows so we can prepend KIND/AGE.
		var rows [][]string
		printer.RowSink = func(cols []string) {
			rows = append(rows, append([]string(nil), cols...))
		}
		for _, info := range g.infos {
			if err := printer.PrintObj(info.Object, io.Discard); err != nil {
				return fmt.Errorf("render %s row: %w", kind, err)
			}
		}

		// Block header: KIND \t <template headers> \t AGE
		if i > 0 {
			fmt.Fprintln(tabw)
		}
		if !o.NoHeaders {
			headerCells := append([]string{"KIND"}, printer.Headers...)
			if !containsHeader(printer.Headers, "AGE") {
				headerCells = append(headerCells, "AGE")
			}
			fmt.Fprintln(tabw, strings.Join(headerCells, "\t"))
		}

		for ri, row := range rows {
			ageCol := ""
			if !containsHeader(printer.Headers, "AGE") {
				if accessor, err := meta.Accessor(g.infos[ri].Object); err == nil {
					ageCol = resourceAge(accessor.GetCreationTimestamp())
				}
			}
			cells := append([]string{kind}, row...)
			if ageCol != "" {
				cells = append(cells, ageCol)
			}
			fmt.Fprintln(tabw, strings.Join(cells, "\t"))
		}
	}

	if structured {
		if len(o.FilterExprs) > 0 {
			filtered, err := filterRows(unifiedHeader, unifiedRows, o.FilterExprs)
			if err != nil {
				return err
			}
			unifiedRows = filtered
		}
		if o.SortColumn != "" {
			if err := sortRows(unifiedHeader, unifiedRows, o.SortColumn); err != nil {
				return err
			}
		}
		outFmt := o.Output
		if outFmt == "" {
			outFmt = "table"
		}
		return renderRows(o.Out, outFmt, unifiedHeader, unifiedRows)
	}

	return tabw.Flush()
}

// containsHeader reports whether the given headers list already includes a
// case-insensitive match for name.
func containsHeader(headers []string, name string) bool {
	for _, h := range headers {
		if strings.EqualFold(h, name) {
			return true
		}
	}
	return false
}

// resourceAge formats a creation timestamp as a compact human duration
// (mirrors what the standard printers do for kubectl's AGE column).
func resourceAge(ts metav1.Time) string {
	if ts.IsZero() {
		return ""
	}
	return duration.HumanDuration(time.Since(ts.Time))
}


func (o *GetOptions) emitStructured(printer *CustomColumnsPrinter, infos []*resource.Info) error {
	var rows [][]string
	printer.RowSink = func(cols []string) { rows = append(rows, cols) }
	for _, info := range infos {
		if err := printer.PrintObj(info.Object, io.Discard); err != nil {
			return fmt.Errorf("failed to render row: %w", err)
		}
	}

	if len(o.FilterExprs) > 0 {
		filtered, err := filterRows(printer.Headers, rows, o.FilterExprs)
		if err != nil {
			return err
		}
		rows = filtered
	}

	if o.SortColumn != "" {
		if err := sortRows(printer.Headers, rows, o.SortColumn); err != nil {
			return err
		}
	}

	if o.Output != "" {
		return renderRows(o.Out, o.Output, printer.Headers, rows)
	}

	// No explicit -o: render the standard table using our own writer.
	return renderRows(o.Out, "table", printer.Headers, rows)
}

func (o *GetOptions) watch() error {
	r := o.buildRequest()

	if err := r.Err(); err != nil {
		return err
	}

	infos, err := r.Infos()
	if err != nil {
		return err
	}
	if multipleGVKsRequested(infos) {
		return i18n.Errorf("watch is only supported on individual resources and resource collections - more than 1 resource was found")
	}

	if len(infos) == 0 {
		fmt.Fprintln(o.ErrOut, o.noResourcesMessage())
		return nil
	}

	printer, err := o.createPrinter(infos)
	if err != nil {
		return err
	}

	outputObjects := ptr.To(!o.WatchOnly)

	// print the current objects
	w := printers.GetNewTabWriter(os.Stdout)
	for _, info := range infos {
		if err := printer.PrintObj(info.Object, w); err != nil {
			return fmt.Errorf("failed to print object: %w", err)
		}
	}

	if printer.CustomTable != nil {
		printer.CustomTable.Render()
	} else {
		w.Flush()
	}

	obj, err := r.Object()
	if err != nil {
		return err
	}
	rv := "0"
	isList := meta.IsListType(obj)
	if isList {
		rv, err = meta.NewAccessor().ResourceVersion(obj)
		if err != nil {
			return err
		}
	}

	if isList {
		*outputObjects = true
	} else {
		*outputObjects = false
	}

	watcher, err := r.Watch(rv)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	intr := interrupt.New(nil, cancel)
	intr.Run(func() error {
		_, err := watchtools.UntilWithoutRetry(ctx, watcher, func(e watch.Event) (bool, error) {
			objToPrint := e.Object
			if o.OutputWatchEvents {
				objToPrint = &metav1.WatchEvent{Type: string(e.Type), Object: runtime.RawExtension{Object: objToPrint}}
			}

			if err := printer.PrintObj(objToPrint, w); err != nil {
				return false, err
			}

			if printer.CustomTable != nil {
				printer.CustomTable.Render()
			} else {
				w.Flush()
			}
			*outputObjects = true
			return false, nil
		})
		return err
	})
	return nil
}

func (o *GetOptions) buildRequest() *resource.Result {
	// Cluster-scoped resources (e.g. mutatingwebhookconfigurations,
	// clusterroles, storageclasses, nodes) don't exist in any namespace.
	// If we pass NamespaceParam(<current-ns>) unchanged the resource builder
	// scopes the LIST to that namespace and the apiserver returns zero rows.
	// Detect the case via the RESTMapper and force AllNamespaces so the
	// builder drops the namespace filter.
	allNamespaces := o.AllNamespaces
	if !allNamespaces && anyClusterScoped(o.factory, o.args) {
		allNamespaces = true
	}
	return o.factory.NewBuilder().
		Unstructured().
		DefaultNamespace().
		NamespaceParam(o.Namespace).
		AllNamespaces(allNamespaces).
		FilenameParam(o.ExplicitNamespace, &o.FilenameOptions).
		LabelSelectorParam(o.LabelSelector).
		FieldSelectorParam(o.FieldSelector).
		Subresource(o.Subresource).
		RequestChunksOf(o.ChunkSize).
		ResourceTypeOrNameArgs(true, o.args...).
		ContinueOnError().
		Latest().
		Flatten().
		Do()
}

// anyClusterScoped reports whether any resource token in args resolves to a
// cluster-scoped Kind. Best-effort: any lookup failure (unknown resource,
// discovery down) is treated as "unknown, assume namespaced" — the caller
// will still hit the standard error paths in the builder. Comma-separated
// alias groups ("pod,svc") and TYPE/NAME forms ("mw/foo") are handled.
//
// Uses two resolution paths per token to match kubectl's behavior:
//  1. ResourceFor — normalizes plurals/singulars/shortnames to a GVR
//  2. KindFor as fallback — handles cases where ResourceFor errors on
//     ambiguity but a preferred version is known
// Either path yields a GroupVersionResource that we then RESTMapping to
// obtain scope. This double-resolution is what fixes the case where
// KindFor alone was returning an error on multi-version resources like
// validatingwebhookconfigurations.
func anyClusterScoped(factory cmdutil.Factory, args []string) bool {
	if len(args) == 0 {
		return false
	}
	mapper, err := factory.ToRESTMapper()
	if err != nil {
		return false
	}
	for _, tok := range splitResourceTokens(args[0]) {
		head, _, _ := strings.Cut(tok, "/")
		if head == "" {
			continue
		}
		if resolveScopeRoot(mapper, head) {
			return true
		}
	}
	return false
}

// resolveScopeRoot returns true when the given user-typed resource token
// resolves to a cluster-scoped Kind. It tries ResourceFor first (which is
// the kubectl-blessed path for plurals/singulars/shortnames), then falls
// back to KindFor for edge cases where ResourceFor rejects the input.
func resolveScopeRoot(mapper meta.RESTMapper, head string) bool {
	// Path 1: ResourceFor — the standard resolver kubectl's builder uses.
	// Chain KindsFor on the resulting GVR to get a Kind for RESTMapping.
	if gvr, err := mapper.ResourceFor(schema.GroupVersionResource{Resource: head}); err == nil {
		if gvks, err := mapper.KindsFor(gvr); err == nil {
			for _, gvk := range gvks {
				if m, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version); err == nil {
					if m.Scope != nil && m.Scope.Name() == meta.RESTScopeNameRoot {
						return true
					}
				}
			}
		}
	}
	// Path 2: KindFor + RESTMapping fallback.
	gvk, err := mapper.KindFor(schema.GroupVersionResource{Resource: head})
	if err != nil {
		return false
	}
	mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		return false
	}
	return mapping.Scope != nil && mapping.Scope.Name() == meta.RESTScopeNameRoot
}

// splitResourceTokens splits kubectl's "type1,type2" multi-type form.
func splitResourceTokens(s string) []string {
	if !strings.Contains(s, ",") {
		return []string{s}
	}
	out := strings.Split(s, ",")
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}

// objectsAreNamespaced reports whether the fetched objects belong to a
// namespaced resource, by checking whether any carries a non-empty
// metadata.namespace. Cluster-scoped resources (nodes, PVs, …) have none, so
// no NAMESPACE column should be added for them even under --all-namespaces.
func objectsAreNamespaced(infos []*resource.Info) bool {
	for _, info := range infos {
		if info == nil {
			continue
		}
		if info.Namespace != "" {
			return true
		}
		if acc, err := meta.Accessor(info.Object); err == nil && acc.GetNamespace() != "" {
			return true
		}
	}
	return false
}

func (o *GetOptions) createPrinter(infos []*resource.Info) (*CustomColumnsPrinter, error) {
	crdTemplateDir := utils.GenerateDirNameByGVK(infos[0].Object.GetObjectKind().GroupVersionKind())

	decoder := scheme.Codecs.UniversalDecoder(scheme.Scheme.PrioritizedVersionsAllGroups()...)

	restConfig, err := o.factory.ToRESTConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get REST config: %w", err)
	}

	// Pick the effective template. When an alias is bound to per-kind
	// templates ('alias set core pod,svc --resource-template pod=debug'),
	// the multi-kind renderer needs a printer per kind — resolve the
	// current kind's binding here. The user's explicit --template flag
	// always wins over alias bindings.
	tplName := o.Template
	if o.aliasName != "" && !o.templateFlagChanged {
		kind := strings.ToLower(infos[0].Object.GetObjectKind().GroupVersionKind().Kind)
		if cfg, err := utils.LoadConfig(); err == nil {
			if t := cfg.ResolveAliasTemplate(o.aliasName, kind); t != "" {
				tplName = t
			}
		}
	}

	printer, err := resolveTemplatePrinter(o.TemplateRootPath, crdTemplateDir, tplName, decoder, restConfig)
	if err != nil {
		return nil, err
	}

	// With --all-namespaces, prepend a NAMESPACE column (leftmost) for
	// namespaced resources, matching `kubectl get -A`. Cluster-scoped objects
	// carry no namespace, so we key off whether the fetched objects actually
	// have one rather than re-resolving scope.
	if o.AllNamespaces && objectsAreNamespaced(infos) {
		printer.WithNamespaceColumn()
	}

	if len(o.Columns) > 0 {
		if err := printer.SelectColumns(o.Columns); err != nil {
			return nil, err
		}
	}

	// Append metadata columns after column selection (so -c never drops them)
	// and before WithCustomTable (which snapshots the header row), matching
	// kubectl's --show-labels / --show-annotations.
	if o.ShowLabels {
		printer.WithMetaColumn("labels")
	}
	if o.ShowAnnotations {
		printer.WithMetaColumn("annotations")
	}

	if o.EnableCustomTable {
		printer.WithCustomTable()
	}
	printer.NoHeaders = o.NoHeaders

	return printer, nil
}

func NewCmdGet(streams genericiooptions.IOStreams) *cobra.Command {
	o := NewGetOptions(streams)

	cmd := &cobra.Command{
		Use:        "get TYPE [NAME ...] [flags]",
		Aliases:    []string{"g"},
		SuggestFor: []string{"list", "show", "fetch", "describe"},
		Short:      "Display resources in custom wide output format",
		Long: `Display one or more resources using custom column templates.

Templates are resolved from the template root directory (set via --template-path or
the config file created by 'init'). For each resource kind, cwide looks for a template
in <root>/<kind>-<group>-<version>/<template>.yaml (falling back to .tpl).`,
		Example: `  # List pods using the default template
  kubectl cwide get pods

  # Get a specific pod in a namespace
  kubectl cwide get pod my-pod -n my-namespace

  # Use a custom template
  kubectl cwide get deployments -t my-template

  # Watch pods
  kubectl cwide get pods -w

  # List across all namespaces
  kubectl cwide get pods -A`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completions.ResourceTypes,
		RunE:              o.Run,
	}

	cmd.AddCommand(NewCmdGetAllResources(streams))

	cmd.Flags().BoolVar(&o.NoHeaders, "no-headers", o.NoHeaders, "When using the default or custom-column output format, don't print headers (default print headers).")
	cmd.Flags().StringVar(&o.Raw, "raw", o.Raw, "Raw URI to request from the server. Uses the transport specified by the kubeconfig file.")
	cmd.Flags().BoolVarP(&o.Watch, "watch", "w", o.Watch, "After listing/getting the requested object, watch for changes.")
	cmd.Flags().BoolVar(&o.WatchOnly, "watch-only", o.WatchOnly, "Watch for changes to the requested object(s), without listing/getting first.")
	cmd.Flags().BoolVar(&o.IgnoreNotFound, "ignore-not-found", o.IgnoreNotFound, "If the requested object does not exist the command will return exit code 0.")
	cmd.Flags().StringVar(&o.FieldSelector, "field-selector", o.FieldSelector, "Selector (field query) to filter on, supports '=', '==', and '!='.(e.g. --field-selector key1=value1,key2=value2). The server only supports a limited number of field queries per type.")
	cmd.Flags().BoolVarP(&o.AllNamespaces, "all-namespaces", "A", o.AllNamespaces, "If present, list the requested object(s) across all namespaces. Namespace in current context is ignored even if specified with --namespace.")
	cmdutil.AddChunkSizeFlag(cmd, &o.ChunkSize)
	cmdutil.AddLabelSelectorFlagVar(cmd, &o.LabelSelector)
	cmdutil.AddSubresourceFlags(cmd, &o.Subresource, "If specified, gets the subresource of the requested object.")

	cmd.Flags().StringVarP(&o.Template, "template", "t", "default", "Name of the column template to use (without extension).")
	_ = cmd.RegisterFlagCompletionFunc("template", completions.TemplateNames)
	cmd.Flags().StringSliceVarP(&o.Columns, "columns", "c", nil, "Comma-separated list of column headers to display (subset of the template's columns, case-insensitive).")
	cmd.Flags().StringVarP(&o.Output, "output", "o", "",
		"Output format. Native (raw resource, like kubectl): yaml, json, name, wide, jsonpath=..., go-template=... "+
			"Template-driven (rendered columns as records): csv, template-yaml, template-json. If empty, prints the standard table.")
	_ = cmd.RegisterFlagCompletionFunc("output", cobra.FixedCompletions(
		[]string{"yaml", "json", "name", "wide", "csv", "template-yaml", "template-json", "jsonpath=", "go-template="},
		cobra.ShellCompDirectiveNoFileComp))
	cmd.Flags().StringVar(&o.SortColumn, "sort-by", "", "Column header to sort rows by (case-insensitive). Numeric strings sort numerically.")
	cmd.Flags().StringArrayVar(&o.FilterExprs, "filter", nil, "Filter rows by column values: COL=val, COL!=val, COL~regex, COL!~regex (repeatable, ANDed).")
	cmd.Flags().BoolVar(&o.ShowLabels, "show-labels", false, "Append a LABELS column with each object's labels as key=value pairs.")
	cmd.Flags().BoolVar(&o.ShowAnnotations, "show-annotations", false, "Append an ANNOTATIONS column with each object's annotations as key=value pairs.")
	cmd.Flags().StringVarP(&o.Namespace, "namespace", "n", "", "If present, the namespace scope for this CLI request.")
	cmd.Flags().StringVar(&o.Context, "context", "", "The name of the kubeconfig context to use.")
	_ = cmd.RegisterFlagCompletionFunc("context", completions.KubeContexts)
	cmd.Flags().BoolVar(&o.EnableCustomTable, "ctable", false, "Enable custom table output with borders.")
	return cmd
}

func multipleGVKsRequested(infos []*resource.Info) bool {
	if len(infos) < 2 {
		return false
	}
	gvk := infos[0].Mapping.GroupVersionKind
	for _, info := range infos {
		if info.Mapping.GroupVersionKind != gvk {
			return true
		}
	}
	return false
}
