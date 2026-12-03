package core2

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type FileReader interface {
	ReadFile(context.Context, string) ([]byte, error)
}
type FileWriter interface {
	WriteFile(context.Context, string, []byte, fs.FileMode) error
}
type Directory interface {
	Stat(context.Context, string) (fs.FileInfo, error)
	ReadDir(context.Context, string) ([]fs.DirEntry, error)
	MkdirAll(context.Context, string, fs.FileMode) error
	Remove(context.Context, string) error
}
type FileSystem interface {
	FileReader
	FileWriter
	Directory
}
type Sandbox interface {
	ID() string
	Files() FileSystem
	Executor() Executor
}
type Executor interface {
	Exec(context.Context, ExecRequest) (ExecResult, error)
}
type ExecRequest struct {
	Script string
	Dir    string
	Env    map[string]string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Dir      string
}
type SandboxCloser interface{ Close(context.Context) error }
type SandboxCapabilities interface {
	Capabilities(context.Context) (string, error)
}
type SandboxGeneration interface{ Generation() string }

// NewSandbox binds file and execution capabilities supplied by the backend.
// Executor may be nil for a file-only sandbox.
func NewSandbox(id string, files FileSystem, executor Executor) (Sandbox, error) {
	if id == "" || files == nil {
		return nil, ErrConfig
	}
	return &sandbox{id: id, files: files, executor: executor}, nil
}

type sandbox struct {
	id       string
	files    FileSystem
	executor Executor
}

func (s *sandbox) ID() string         { return s.id }
func (s *sandbox) Files() FileSystem  { return s.files }
func (s *sandbox) Executor() Executor { return s.executor }

// MemoryFileSystem uses slash-separated absolute paths.
type MemoryFileSystem struct {
	mu      sync.RWMutex
	entries map[string]memoryFile
}
type memoryFile struct {
	data     []byte
	mode     fs.FileMode
	modified time.Time
}

func NewMemoryFileSystem() *MemoryFileSystem {
	return &MemoryFileSystem{entries: map[string]memoryFile{"/": {mode: fs.ModeDir | 0o755}}}
}
func (f *MemoryFileSystem) ReadFile(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name = path.Clean("/" + name)
	f.mu.RLock()
	defer f.mu.RUnlock()
	entry, ok := f.entries[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if entry.mode.IsDir() {
		return nil, fs.ErrInvalid
	}
	return append([]byte(nil), entry.data...), nil
}
func (f *MemoryFileSystem) WriteFile(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name = path.Clean("/" + name)
	f.mu.Lock()
	defer f.mu.Unlock()
	parent, ok := f.entries[path.Dir(name)]
	if !ok {
		return fs.ErrNotExist
	}
	if !parent.mode.IsDir() {
		return fs.ErrInvalid
	}
	if old, ok := f.entries[name]; ok && old.mode.IsDir() {
		return fs.ErrInvalid
	}
	f.entries[name] = memoryFile{data: append([]byte(nil), data...), mode: mode.Perm(), modified: time.Now()}
	return nil
}
func (f *MemoryFileSystem) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name = path.Clean("/" + name)
	f.mu.RLock()
	defer f.mu.RUnlock()
	entry, ok := f.entries[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return fileInfo{name: path.Base(name), size: int64(len(entry.data)), mode: entry.mode, modified: entry.modified}, nil
}
func (f *MemoryFileSystem) ReadDir(ctx context.Context, name string) ([]fs.DirEntry, error) {
	info, err := f.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	name = path.Clean("/" + name)
	f.mu.RLock()
	defer f.mu.RUnlock()
	var entries []fs.DirEntry
	for key, value := range f.entries {
		if key != name && path.Dir(key) == name {
			entries = append(entries, fs.FileInfoToDirEntry(fileInfo{name: path.Base(key), size: int64(len(value.data)), mode: value.mode, modified: value.modified}))
		}
	}
	sortEntries(entries)
	return entries, nil
}
func (f *MemoryFileSystem) MkdirAll(ctx context.Context, name string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name = path.Clean("/" + name)
	f.mu.Lock()
	defer f.mu.Unlock()
	current := ""
	for _, part := range strings.Split(strings.TrimPrefix(name, "/"), "/") {
		current += "/" + part
		if entry, ok := f.entries[current]; ok {
			if !entry.mode.IsDir() {
				return fs.ErrInvalid
			}
			continue
		}
		f.entries[current] = memoryFile{mode: fs.ModeDir | mode.Perm(), modified: time.Now()}
	}
	return nil
}
func (f *MemoryFileSystem) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name = path.Clean("/" + name)
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "/" {
		return fs.ErrPermission
	}
	if _, ok := f.entries[name]; !ok {
		return fs.ErrNotExist
	}
	for key := range f.entries {
		if strings.HasPrefix(key, name+"/") {
			return fs.ErrInvalid
		}
	}
	delete(f.entries, name)
	return nil
}

type fileInfo struct {
	name     string
	size     int64
	mode     fs.FileMode
	modified time.Time
}

func (f fileInfo) Name() string       { return f.name }
func (f fileInfo) Size() int64        { return f.size }
func (f fileInfo) Mode() fs.FileMode  { return f.mode }
func (f fileInfo) ModTime() time.Time { return f.modified }
func (f fileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fileInfo) Sys() any           { return nil }

// LocalFileSystem exposes a directory through os.Root, including symlink confinement.
type LocalFileSystem struct{ root *os.Root }

func NewLocalFileSystem(dir string) (*LocalFileSystem, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &LocalFileSystem{root: root}, nil
}
func localPath(name string) string {
	return filepath.FromSlash(strings.TrimPrefix(path.Clean("/"+name), "/"))
}
func (f *LocalFileSystem) ReadFile(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.root.ReadFile(localPath(name))
}
func (f *LocalFileSystem) WriteFile(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.root.WriteFile(localPath(name), data, mode)
}
func (f *LocalFileSystem) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name = localPath(name)
	if name == "" {
		name = "."
	}
	return f.root.Stat(name)
}
func (f *LocalFileSystem) ReadDir(ctx context.Context, name string) ([]fs.DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name = localPath(name)
	if name == "" {
		name = "."
	}
	dir, err := f.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	sortEntries(entries)
	return entries, err
}
func (f *LocalFileSystem) MkdirAll(ctx context.Context, name string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.root.MkdirAll(localPath(name), mode)
}
func (f *LocalFileSystem) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.root.Remove(localPath(name))
}
func (f *LocalFileSystem) Close() error { return f.root.Close() }
