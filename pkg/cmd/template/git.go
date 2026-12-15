package template

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kubectl-cwide/pkg/utils"
	"github.com/spf13/cobra"
)

const defaultTemplateRepo = "https://github.com/reborn1867/kubectl-cwide-templates"

var templateExtensions = []string{".yaml", ".yml", ".tpl"}

func NewCmdImport() *cobra.Command { return newGitTemplateCommand(false) }
func NewCmdExport() *cobra.Command { return newGitTemplateCommand(true) }

func newGitTemplateCommand(export bool) *cobra.Command {
	var repo, branch, message string
	verb, description := "import", "Download templates from a Git repository"
	if export {
		verb, description = "export", "Upload local templates to a Git repository"
	}
	cmd := &cobra.Command{
		Use: verb, Short: description, Args: cobra.NoArgs,
		Long: description + `.

Resource directories (e.g. pod--v1) and _shared helpers live at the repository
root. YAML and .tpl files are copied without changing their contents. Templates
with the same resource directory and name are overwritten, even across formats;
unrelated templates are kept. Git must be installed. Export also requires Git
author configuration and permission to push; it commits and pushes directly to
the selected branch. Import never modifies the remote repository.`,
		Example: fmt.Sprintf(`  kubectl cwide template %s
  kubectl cwide template %s --repo https://github.com/myorg/templates --branch main
  kubectl cwide template %s --template-path /tmp/cwide`, verb, verb, verb),
		RunE: func(cmd *cobra.Command, args []string) error {
			local, err := utils.ResolveTemplatePath(cmd)
			if err != nil {
				return fmt.Errorf("resolve template path: %w", err)
			}
			if strings.TrimSpace(repo) == "" {
				return fmt.Errorf("--repo must not be empty")
			}
			if branch != "" {
				if _, err := runTemplateGit(cmd.Context(), "", "check-ref-format", "--branch", branch); err != nil {
					return fmt.Errorf("invalid branch: %w", err)
				}
			}
			// Check local export inputs before contacting the remote.
			if export {
				if _, err := collectGitTemplates(local); err != nil {
					return err
				}
			}
			tmp, err := os.MkdirTemp("", "cwide-templates-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
			checkout := filepath.Join(tmp, "repo")
			cloneArgs := []string{"clone", "--single-branch"}
			if branch != "" {
				cloneArgs = append(cloneArgs, "--branch", branch)
			}
			cloneArgs = append(cloneArgs, "--", repo, checkout)
			if _, err := runTemplateGit(cmd.Context(), "", cloneArgs...); err != nil {
				return fmt.Errorf("clone templates repository: %w", err)
			}
			source, destination := checkout, local
			if export {
				source, destination = local, checkout
			}
			files, err := collectGitTemplates(source)
			if err != nil {
				return err
			}
			if err := copyGitTemplates(source, destination, files); err != nil {
				return err
			}
			if !export {
				fmt.Fprintf(cmd.OutOrStdout(), "Imported %d template file(s) from %s into %s.\n", len(files), repo, local)
				return nil
			}
			// Only stage directories containing templates, not repository metadata.
			addArgs := []string{"add", "--all", "--"}
			seen := map[string]bool{}
			for _, file := range files {
				dir := filepath.Dir(file)
				if !seen[dir] {
					addArgs = append(addArgs, dir)
					seen[dir] = true
				}
			}
			if _, err := runTemplateGit(cmd.Context(), checkout, addArgs...); err != nil {
				return err
			}
			changes, err := runTemplateGit(cmd.Context(), checkout, "diff", "--cached", "--name-only")
			if err != nil {
				return err
			}
			if strings.TrimSpace(changes) == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "Templates are already up to date; nothing to export.")
				return nil
			}
			if _, err := runTemplateGit(cmd.Context(), checkout, "commit", "-m", message); err != nil {
				return fmt.Errorf("commit templates (configure git user.name and user.email): %w", err)
			}
			if _, err := runTemplateGit(cmd.Context(), checkout, "push", "origin", "HEAD"); err != nil {
				return fmt.Errorf("push templates (check repository write access): %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Exported %d template file(s) to %s.\n", len(files), repo)
			return nil
		},
	}
	cmd.Flags().StringVar(&repo, "repo", defaultTemplateRepo, "Git repository URL or local Git repository path")
	cmd.Flags().StringVar(&branch, "branch", "", "Existing branch to import from or export to (default: repository default branch)")
	if export {
		cmd.Flags().StringVar(&message, "message", "Export kubectl-cwide templates", "Git commit message")
	}
	return cmd
}

func runTemplateGit(ctx context.Context, dir string, args ...string) (string, error) {
	// Do not let platform-wide Git defaults rewrite template bytes on checkout
	// or commit (Git for Windows commonly enables core.autocrlf).
	gitArgs := append([]string{"-c", "core.autocrlf=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

// Only copy regular template files immediately inside resource directories.
// In particular, repository YAML metadata and symlinks are not templates.
func collectGitTemplates(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read template root %s: %w", root, err)
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") ||
			(entry.Name() != "_shared" && !strings.Contains(entry.Name(), "-")) {
			continue
		}
		children, err := os.ReadDir(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if !isGitTemplate(child.Name()) {
				continue
			}
			info, err := child.Info()
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("template %s is not a regular file", filepath.Join(entry.Name(), child.Name()))
			}
			files = append(files, filepath.Join(entry.Name(), child.Name()))
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no templates found in %s", root)
	}
	return files, nil
}

func isGitTemplate(name string) bool {
	for _, ext := range templateExtensions {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// Reject symlinks at the destination root and below, including existing files.
// Ancestors above the user-selected root may legitimately be symlinks, such as
// /var -> /private/var on macOS; they do not redirect writes out of that root.
func checkTemplateDestination(path, root string) error {
	for {
		info, err := os.Lstat(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink destination %s", path)
		}
		if path == root {
			return nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return fmt.Errorf("destination is outside template root %s", root)
		}
		path = parent
	}
}

func copyGitTemplates(source, destination string, files []string) error {
	var err error
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	incoming := map[string]bool{}
	for _, file := range files {
		incoming[file] = true
	}
	// Preflight every target before overwriting anything.
	for _, file := range files {
		stem := strings.TrimSuffix(file, filepath.Ext(file))
		for _, ext := range templateExtensions {
			path := filepath.Join(destination, stem+ext)
			if err := checkTemplateDestination(path, destination); err != nil {
				return err
			}
			if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
				return fmt.Errorf("destination %s is not a regular file", path)
			}
		}
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(source, file))
		if err != nil {
			return err
		}
		target := filepath.Join(destination, file)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0644); err != nil {
			return fmt.Errorf("write template %s: %w", target, err)
		}
		// Remove stale formats that would otherwise shadow the imported name.
		stem := strings.TrimSuffix(file, filepath.Ext(file))
		for _, ext := range templateExtensions {
			other := stem + ext
			if !incoming[other] {
				if err := os.Remove(filepath.Join(destination, other)); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	return nil
}
