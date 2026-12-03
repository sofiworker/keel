package core2

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceBackends(t *testing.T) {
	for _, backend := range []string{"memory", "local"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			var files FileSystem
			if backend == "memory" {
				files = NewMemoryFileSystem()
			} else {
				local, err := NewLocalFileSystem(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := local.Close(); err != nil {
						t.Error(err)
					}
				})
				files = local
			}
			if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := files.WriteFile(ctx, "/reference", []byte("ref"), 0o600); err != nil {
				t.Fatal(err)
			}
			box, err := NewSandbox("box", files, nil)
			if err != nil {
				t.Fatal(err)
			}
			workspace := Workspace{ID: "project", Revision: "1", WorkingDir: "/project", Resources: []ResourceBinding{{Name: "reference", Path: "/reference"}}}
			binding, err := (DefaultWorkspaceResolver{}).Resolve(ctx, box, workspace)
			if err != nil {
				t.Fatal(err)
			}
			if binding.ResolvePath("a.txt") != "/project/a.txt" {
				t.Fatal(binding)
			}
			if target, err := binding.Resource("reference"); err != nil || target != "/reference" {
				t.Fatal(target, err)
			}
			if err := files.WriteFile(ctx, binding.ResolvePath("a.txt"), []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
			data, err := files.ReadFile(ctx, "/project/a.txt")
			if err != nil || string(data) != "data" {
				t.Fatal(string(data), err)
			}
			entries, err := files.ReadDir(ctx, "/project")
			if err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
			if err := files.Remove(ctx, "/project/a.txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := files.Stat(ctx, "/project/a.txt"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			workspace.Resources = append(workspace.Resources, workspace.Resources[0])
			if _, err := (DefaultWorkspaceResolver{}).Resolve(ctx, box, workspace); !errors.Is(err, ErrConfig) {
				t.Fatal(err)
			}
		})
	}
}
func TestLocalFileSystemRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalFileSystem(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := files.Close(); err != nil {
			t.Error(err)
		}
	})
	data, err := files.ReadFile(context.Background(), "../../file")
	if err != nil || string(data) != "x" {
		t.Fatal(data, err)
	}
}

type fileExecutor struct{ files FileSystem }

func (e fileExecutor) Exec(ctx context.Context, req ExecRequest) (ExecResult, error) {
	data, err := e.files.ReadFile(ctx, req.Dir+"/file")
	return ExecResult{Stdout: string(data), Dir: req.Dir}, err
}
func TestExecutorSeesWorkspaceFiles(t *testing.T) {
	ctx := context.Background()
	files := NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := files.WriteFile(ctx, "/project/file", []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	box, err := NewSandbox("box", files, fileExecutor{files})
	if err != nil {
		t.Fatal(err)
	}
	result, err := box.Executor().Exec(ctx, ExecRequest{Dir: "/project"})
	if err != nil || result.Stdout != "shared" {
		t.Fatal(result, err)
	}
}
