package template

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runTemplateGit(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func writeGitTemplate(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func assertGitTemplate(t *testing.T, root, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || string(data) != want {
		t.Fatalf("%s: got %q, error %v; want %q", name, data, err, want)
	}
}

func newTestTemplateRepo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := runTemplateGit(context.Background(), "", "--version"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_AUTHOR_NAME", "Template Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Template Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	// Exercise byte-preserving transfers even with the Windows Git default.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.autocrlf")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	remote := filepath.Join(t.TempDir(), "remote.git")
	testGit(t, "", "init", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(t.TempDir(), "seed")
	testGit(t, "", "clone", "--", remote, seed)
	writeGitTemplate(t, seed, "pod--v1/default.yaml", "columns: []\n")
	writeGitTemplate(t, seed, "pod--v1/keep.tpl", "NAME\n.metadata.name\n")
	writeGitTemplate(t, seed, "_shared/helpers.tpl", "{{define \"helper\"}}ok{{end}}")
	writeGitTemplate(t, seed, ".github/workflows/check.yaml", "not a template")
	writeGitTemplate(t, seed, "README.md", "repository metadata")
	testGit(t, seed, "add", ".")
	testGit(t, seed, "commit", "-m", "Seed templates")
	testGit(t, seed, "push", "origin", "HEAD")
	return remote, seed
}

func executeGitTemplate(t *testing.T, export bool, root, repo string, extra ...string) (string, error) {
	t.Helper()
	parent := &cobra.Command{Use: "cwide", SilenceUsage: true, SilenceErrors: true}
	parent.PersistentFlags().String("template-path", "", "")
	parent.AddCommand(NewCmdTemplate())
	buf := &bytes.Buffer{}
	parent.SetOut(buf)
	parent.SetErr(buf)
	verb := "import"
	if export {
		verb = "export"
	}
	args := []string{"template", verb, "--template-path", root, "--repo", repo}
	parent.SetArgs(append(args, extra...))
	err := parent.Execute()
	return buf.String(), err
}

func TestGitTemplateImport(t *testing.T) {
	remote, _ := newTestTemplateRepo(t)
	local := filepath.Join(t.TempDir(), "templates")
	writeGitTemplate(t, local, "pod--v1/default.tpl", "old format")
	writeGitTemplate(t, local, "pod--v1/default.yaml", "old content")
	writeGitTemplate(t, local, "service--v1/local.yml", "keep local")
	out, err := executeGitTemplate(t, false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Imported 3 template file(s)") {
		t.Fatalf("unexpected output: %s", out)
	}
	assertGitTemplate(t, local, "pod--v1/default.yaml", "columns: []\n")
	assertGitTemplate(t, local, "service--v1/local.yml", "keep local")
	assertGitTemplate(t, local, "_shared/helpers.tpl", "{{define \"helper\"}}ok{{end}}")
	for _, absent := range []string{"pod--v1/default.tpl", ".github", "README.md", ".git"} {
		if _, err := os.Stat(filepath.Join(local, absent)); !os.IsNotExist(err) {
			t.Errorf("unexpected imported file %s", absent)
		}
	}
}

func TestGitTemplateExportAndNoOp(t *testing.T) {
	remote, seed := newTestTemplateRepo(t)
	local := t.TempDir()
	writeGitTemplate(t, local, "pod--v1/default.tpl", "new format")
	writeGitTemplate(t, local, "deployment-apps-v1/custom.yml", "columns: []\n")
	writeGitTemplate(t, local, "_shared/helpers.tpl", "new helper")
	writeGitTemplate(t, local, "README.md", "do not export")
	out, err := executeGitTemplate(t, true, local, remote, "--branch", "main", "--message", "Share templates")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Exported 3 template file(s)") {
		t.Fatalf("unexpected output: %s", out)
	}
	testGit(t, seed, "pull", "--ff-only")
	assertGitTemplate(t, seed, "pod--v1/default.tpl", "new format")
	assertGitTemplate(t, seed, "pod--v1/keep.tpl", "NAME\n.metadata.name\n")
	assertGitTemplate(t, seed, "deployment-apps-v1/custom.yml", "columns: []\n")
	assertGitTemplate(t, seed, "README.md", "repository metadata")
	if _, err := os.Stat(filepath.Join(seed, "pod--v1/default.yaml")); !os.IsNotExist(err) {
		t.Fatal("old YAML format must not shadow exported tpl")
	}
	if got := testGit(t, seed, "log", "-1", "--format=%s"); got != "Share templates" {
		t.Fatalf("unexpected commit message: %s", got)
	}
	before := testGit(t, seed, "rev-parse", "HEAD")
	out, err = executeGitTemplate(t, true, local, remote)
	if err != nil || !strings.Contains(out, "nothing to export") {
		t.Fatalf("no-op export: %s, %v", out, err)
	}
	if after := testGit(t, "", "--git-dir", remote, "rev-parse", "HEAD"); before != after {
		t.Fatal("no-op export created a commit")
	}
}

func TestGitTemplateImportBranch(t *testing.T) {
	remote, seed := newTestTemplateRepo(t)
	testGit(t, seed, "switch", "-c", "custom")
	writeGitTemplate(t, seed, "pod--v1/default.yaml", "custom branch")
	testGit(t, seed, "add", ".")
	testGit(t, seed, "commit", "-m", "Branch templates")
	testGit(t, seed, "push", "origin", "HEAD")
	local := t.TempDir()
	if _, err := executeGitTemplate(t, false, local, remote, "--branch", "custom"); err != nil {
		t.Fatal(err)
	}
	assertGitTemplate(t, local, "pod--v1/default.yaml", "custom branch")
}

func TestGitTemplateExportEmptyRepo(t *testing.T) {
	_, _ = newTestTemplateRepo(t)
	remote := filepath.Join(t.TempDir(), "empty.git")
	testGit(t, "", "init", "--bare", "--initial-branch=main", remote)
	local := t.TempDir()
	writeGitTemplate(t, local, "pod--v1/default.yaml", "first template")
	if _, err := executeGitTemplate(t, true, local, remote); err != nil {
		t.Fatal(err)
	}
	if got := testGit(t, "", "--git-dir", remote, "show", "HEAD:pod--v1/default.yaml"); got != "first template" {
		t.Fatalf("unexpected initial export: %s", got)
	}
}

func TestGitTemplateRemoteSymlinksAndMissingBranch(t *testing.T) {
	remote, seed := newTestTemplateRepo(t)
	local := t.TempDir()
	writeGitTemplate(t, local, "pod--v1/default.yaml", "local template")
	if _, err := executeGitTemplate(t, false, local, remote, "--branch", "missing"); err == nil {
		t.Fatal("expected missing branch error")
	}
	assertGitTemplate(t, local, "pod--v1/default.yaml", "local template")
	if err := os.Remove(filepath.Join(seed, "pod--v1/default.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../README.md", filepath.Join(seed, "pod--v1/default.yaml")); err != nil {
		t.Fatal(err)
	}
	testGit(t, seed, "add", ".")
	testGit(t, seed, "commit", "-m", "Symlink template")
	testGit(t, seed, "push", "origin", "HEAD")
	before := testGit(t, seed, "rev-parse", "HEAD")
	if _, err := executeGitTemplate(t, false, local, remote); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected remote template symlink error, got %v", err)
	}
	if _, err := executeGitTemplate(t, true, local, remote); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected remote destination symlink error, got %v", err)
	}
	assertGitTemplate(t, local, "pod--v1/default.yaml", "local template")
	if after := testGit(t, "", "--git-dir", remote, "rev-parse", "HEAD"); before != after {
		t.Fatal("failed export changed the remote")
	}
}

func TestGitTemplateRejectSymlinks(t *testing.T) {
	remote, _ := newTestTemplateRepo(t)
	for _, component := range []string{"root", "directory", "file", "alternate-format"} {
		t.Run(component, func(t *testing.T) {
			local := t.TempDir()
			outside := t.TempDir()
			writeGitTemplate(t, outside, "untouched.yaml", "original")
			var link, target string
			switch component {
			case "root":
				local = filepath.Join(local, "templates")
				link, target = local, outside
			case "directory":
				link, target = filepath.Join(local, "pod--v1"), outside
			default:
				if err := os.MkdirAll(filepath.Join(local, "pod--v1"), 0755); err != nil {
					t.Fatal(err)
				}
				ext := ".yaml"
				if component == "alternate-format" {
					ext = ".tpl"
				}
				link, target = filepath.Join(local, "pod--v1/default"+ext), filepath.Join(outside, "untouched.yaml")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if _, err := executeGitTemplate(t, false, local, remote); err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("expected symlink error, got %v", err)
			}
			assertGitTemplate(t, outside, "untouched.yaml", "original")
		})
	}
}

func TestGitTemplateAllowsSymlinkAboveRoot(t *testing.T) {
	remote, _ := newTestTemplateRepo(t)
	parent := t.TempDir()
	alias := filepath.Join(t.TempDir(), "parent-alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	for _, existing := range []bool{false, true} {
		name := "new-root"
		if existing {
			name = "existing-root"
			if err := os.Mkdir(filepath.Join(parent, name), 0755); err != nil {
				t.Fatal(err)
			}
		}
		local := filepath.Join(alias, name)
		if _, err := executeGitTemplate(t, false, local, remote); err != nil {
			t.Fatalf("import through ancestor symlink: %v", err)
		}
		assertGitTemplate(t, local, "pod--v1/default.yaml", "columns: []\n")
		writeGitTemplate(t, local, "pod--v1/default.yaml", "updated\r\n")
		if _, err := executeGitTemplate(t, true, local, remote); err != nil {
			t.Fatalf("export through ancestor symlink: %v", err)
		}
		got, err := runTemplateGit(context.Background(), "", "--git-dir", remote, "show", "HEAD:pod--v1/default.yaml")
		if err != nil || got != "updated\r\n" {
			t.Fatalf("unexpected exported template: %q, %v", got, err)
		}
		// Reset the remote fixture before exercising the next root.
		seed := filepath.Join(t.TempDir(), "reset")
		testGit(t, "", "clone", "--", remote, seed)
		writeGitTemplate(t, seed, "pod--v1/default.yaml", "columns: []\n")
		testGit(t, seed, "add", ".")
		testGit(t, seed, "commit", "-m", "Reset template")
		testGit(t, seed, "push", "origin", "HEAD")
	}
}

func TestGitTemplateCollectionAndValidation(t *testing.T) {
	root := t.TempDir()
	if _, err := collectGitTemplates(root); err == nil {
		t.Fatal("expected error for empty template root")
	}
	writeGitTemplate(t, root, "pod--v1/default.yaml", "yaml")
	writeGitTemplate(t, root, "pod--v1/default.tpl", "tpl")
	writeGitTemplate(t, root, "pod--v1/readme.txt", "not a template")
	files, err := collectGitTemplates(root)
	if err != nil || len(files) != 2 {
		t.Fatalf("collect: %v, %v", files, err)
	}
	dest := t.TempDir()
	if err := copyGitTemplates(root, dest, files); err != nil {
		t.Fatal(err)
	}
	assertGitTemplate(t, dest, "pod--v1/default.yaml", "yaml")
	assertGitTemplate(t, dest, "pod--v1/default.tpl", "tpl")
	if err := os.Symlink(filepath.Join(root, "pod--v1/default.yaml"), filepath.Join(root, "pod--v1/link.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectGitTemplates(root); err == nil {
		t.Fatal("expected source symlink rejection")
	}
	for _, cmd := range []*cobra.Command{NewCmdImport(), NewCmdExport()} {
		if got := cmd.Flag("repo").DefValue; got != defaultTemplateRepo {
			t.Fatalf("unexpected default repo %s", got)
		}
	}
	if _, err := executeGitTemplate(t, false, dest, ""); err == nil {
		t.Fatal("expected empty repo error")
	}
	if _, err := executeGitTemplate(t, false, dest, "unused", "--branch", "--bad"); err == nil {
		t.Fatal("expected invalid branch error")
	}
	if _, err := executeGitTemplate(t, true, t.TempDir(), "unused"); err == nil || !strings.Contains(err.Error(), "no templates") {
		t.Fatalf("expected no templates error before clone, got %v", err)
	}
}
