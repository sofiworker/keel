package agent

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"sort"
)

type Workspace struct {
	ID         string
	Revision   string
	WorkingDir string
	Resources  []ResourceBinding
}
type ResourceBinding struct {
	Name string
	Path string
}
type ResolvedResource = ResourceBinding
type WorkspaceBinding struct {
	SandboxID         string
	SandboxGeneration string
	WorkspaceID       string
	WorkspaceRevision string
	WorkingDir        string
	Resources         []ResolvedResource
}
type WorkspaceSnapshot struct {
	Binding           WorkspaceBinding
	CapabilityVersion string
}
type WorkspaceContext struct {
	AgentID   string
	SessionID string
	SandboxID string
}
type WorkspaceProvider interface {
	Resolve(context.Context, WorkspaceContext) (Workspace, error)
}
type WorkspaceProviderFunc func(context.Context, WorkspaceContext) (Workspace, error)

func (f WorkspaceProviderFunc) Resolve(ctx context.Context, input WorkspaceContext) (Workspace, error) {
	return f(ctx, input)
}

type WorkspaceResolver interface {
	Resolve(context.Context, Sandbox, Workspace) (WorkspaceBinding, error)
}
type DefaultWorkspaceResolver struct{}

func (DefaultWorkspaceResolver) Resolve(ctx context.Context, box Sandbox, workspace Workspace) (WorkspaceBinding, error) {
	if box == nil || workspace.ID == "" || !path.IsAbs(workspace.WorkingDir) {
		return WorkspaceBinding{}, ErrConfig
	}
	info, err := box.Files().Stat(ctx, workspace.WorkingDir)
	if err != nil {
		return WorkspaceBinding{}, fmt.Errorf("workspace directory: %w", err)
	}
	if !info.IsDir() {
		return WorkspaceBinding{}, fs.ErrInvalid
	}
	seen := make(map[string]bool)
	resources := append([]ResourceBinding(nil), workspace.Resources...)
	for i := range resources {
		resource := &resources[i]
		if resource.Name == "" || seen[resource.Name] || !path.IsAbs(resource.Path) {
			return WorkspaceBinding{}, ErrConfig
		}
		seen[resource.Name] = true
		resource.Path = path.Clean(resource.Path)
		if _, err := box.Files().Stat(ctx, resource.Path); err != nil {
			return WorkspaceBinding{}, fmt.Errorf("resource %s: %w", resource.Name, err)
		}
	}
	result := WorkspaceBinding{SandboxID: box.ID(), WorkspaceID: workspace.ID, WorkspaceRevision: workspace.Revision, WorkingDir: path.Clean(workspace.WorkingDir), Resources: resources}
	if identity, ok := box.(SandboxGeneration); ok {
		result.SandboxGeneration = identity.Generation()
	}
	return result, nil
}
func (w WorkspaceBinding) ResolvePath(name string) string {
	if path.IsAbs(name) {
		return path.Clean(name)
	}
	return path.Join(w.WorkingDir, name)
}
func (w WorkspaceBinding) Resource(name string) (string, error) {
	for _, resource := range w.Resources {
		if resource.Name == name {
			return resource.Path, nil
		}
	}
	return "", ErrNotFound
}
func sortEntries(entries []fs.DirEntry) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
}
