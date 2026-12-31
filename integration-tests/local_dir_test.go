package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalDir(t *testing.T) {
	t.Parallel()
	// Resolve symlinks, e.g. in the macOS temporary directory, as PHP's getcwd() does.
	repo, err := filepath.EvalSymlinks(initGitRepo(t))
	require.NoError(t, err)
	localDir := filepath.Join(repo, ".platform", "local")
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "builds"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "project.yaml"), []byte("id: abc123\n"), 0o644))
	subdir := filepath.Join(repo, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o755))

	f := newCommandFactory(t, "", "")
	f.dir = subdir

	assertTrimmed(t, repo, f.Run("local:dir"))
	assertTrimmed(t, localDir, f.Run("local:dir", "local"))
	assertTrimmed(t, filepath.Join(localDir, "builds"), f.Run("local:dir", "builds"))

	_, stderr, err := f.RunCombinedOutput("local:dir", "shared")
	assertExitCode(t, 1, err)
	assert.Contains(t, stderr, "Directory not found: "+filepath.Join(localDir, "shared"))

	_, stderr, err = f.RunCombinedOutput("local:dir", "other")
	assertExitCode(t, 1, err)
	assert.Contains(t, stderr, "Unknown subdirectory: other")

	f.dir = t.TempDir()
	_, stderr, err = f.RunCombinedOutput("local:dir")
	assertExitCode(t, 2, err)
	assert.Contains(t, stderr, "Project root not found.")
}

// TestLocalDirExactPath checks that a path that looks like the legacy CLI's console markup is not changed.
func TestLocalDirExactPath(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("file names cannot contain < or > on Windows")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(parent, "<info>repo")
	require.NoError(t, os.Rename(initGitRepo(t), repo))
	localDir := filepath.Join(repo, ".platform", "local")
	require.NoError(t, os.MkdirAll(localDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "project.yaml"), []byte("id: abc123\n"), 0o644))

	f := newCommandFactory(t, "", "")
	f.dir = repo
	assert.Equal(t, repo+"\n", f.Run("local:dir", "--ansi"))
}
