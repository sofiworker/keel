package core2

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sync"
)

const LoadTools = "load_tools"

type Handler func(context.Context, CallContext, json.RawMessage) (Output, error)
type Spec struct {
	Definition ToolDefinition
	Version    string
	Run        Handler
	Validate   func(json.RawMessage) error
}
type CallContext struct {
	SessionID   string
	TurnID      string
	CallID      string
	ExecutionID string
	Sandbox     Sandbox
	Workspace   WorkspaceBinding
}
type Output struct {
	Text     string
	IsError  bool
	Deferred bool
}
type ToolSelection struct {
	Name    string
	Version string
}
type ToolResolveContext struct {
	SessionID     string
	TurnID        string
	AgentRevision string
	Workspace     WorkspaceSnapshot
	Loaded        []ToolSelection
	Model         Model
	Artifacts     bool
}
type ToolSnapshot struct {
	Revision string
	Tools    []Spec
}
type ToolProvider interface {
	Resolve(context.Context, ToolResolveContext) (ToolSnapshot, error)
}
type ToolProviderFunc func(context.Context, ToolResolveContext) (ToolSnapshot, error)

func (f ToolProviderFunc) Resolve(ctx context.Context, input ToolResolveContext) (ToolSnapshot, error) {
	return f(ctx, input)
}

type WorkspaceToolSource interface {
	Tools(context.Context) (ToolSnapshot, error)
}

// Toolset is a dynamically replaceable catalog. A Resolve result pins handlers.
type Toolset struct {
	mu       sync.RWMutex
	revision uint64
	tools    []Spec
}

func NewToolset(tools ...Spec) (*Toolset, error) {
	set := &Toolset{}
	if err := set.Replace(tools...); err != nil {
		return nil, err
	}
	return set, nil
}
func (s *Toolset) Replace(tools ...Spec) error {
	if err := validateTools(tools); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools = append([]Spec(nil), tools...)
	s.revision++
	return nil
}
func (s *Toolset) Resolve(ctx context.Context, _ ToolResolveContext) (ToolSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return ToolSnapshot{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ToolSnapshot{Revision: fmt.Sprint(s.revision), Tools: append([]Spec(nil), s.tools...)}, nil
}
func validateTools(tools []Spec) error {
	seen := make(map[string]bool)
	for _, spec := range tools {
		var schema map[string]json.RawMessage
		if !toolNamePattern.MatchString(spec.Definition.Name) || seen[spec.Definition.Name] || spec.Run == nil || json.Unmarshal([]byte(spec.Definition.InputSchema), &schema) != nil || string(schema["type"]) != `"object"` {
			return fmt.Errorf("%w: tool %q", ErrConfig, spec.Definition.Name)
		}
		seen[spec.Definition.Name] = true
	}
	return nil
}

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s ToolSnapshot) find(name string) (Spec, bool) {
	for _, spec := range s.Tools {
		if spec.Definition.Name == name {
			return spec, true
		}
	}
	return Spec{}, false
}
func (s ToolSnapshot) definitions() []ToolDefinition {
	result := make([]ToolDefinition, 0, len(s.Tools))
	for _, spec := range s.Tools {
		result = append(result, spec.Definition)
	}
	return result
}

type Decision uint8

const (
	Ask Decision = iota
	Allow
	Deny
)

type ToolAuthorization struct {
	CallContext
	Call           ToolCall
	ToolVersion    string
	PolicyRevision string
}
type ToolAuthorizer interface {
	Authorize(context.Context, ToolAuthorization) (Decision, error)
}
type AuthorizerFunc func(context.Context, ToolAuthorization) (Decision, error)

func (f AuthorizerFunc) Authorize(ctx context.Context, input ToolAuthorization) (Decision, error) {
	return f(ctx, input)
}

type ToolRule struct {
	Tool     string
	Decision Decision
	Match    func(json.RawMessage) bool
}
type ToolPolicy struct {
	Revision     string
	Available    []string
	AlwaysLoaded []string
	Rules        []ToolRule
	Default      Decision
}

func copyPolicy(policy ToolPolicy) ToolPolicy {
	policy.Available = slices.Clone(policy.Available)
	policy.AlwaysLoaded = slices.Clone(policy.AlwaysLoaded)
	policy.Rules = slices.Clone(policy.Rules)
	return policy
}
func (p ToolPolicy) permits(name string) bool {
	return slices.Contains(p.Available, "*") || slices.Contains(p.Available, name)
}
func (p ToolPolicy) authorize(call ToolCall) Decision {
	decision := p.Default
	matched := false
	for _, rule := range p.Rules {
		if rule.Tool != "*" && rule.Tool != call.Name {
			continue
		}
		if rule.Match != nil && !rule.Match(json.RawMessage(call.Arguments)) {
			continue
		}
		if rule.Decision == Deny {
			return Deny
		}
		if !matched || rule.Decision == Ask {
			decision = rule.Decision
		}
		matched = true
	}
	return decision
}
