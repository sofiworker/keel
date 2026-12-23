package agent

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type Limits struct {
	QueueCapacity     int
	MaxModelCalls     int
	MaxToolCalls      int
	MaxCompactions    int
	ToolTimeout       time.Duration
	ApprovalTimeout   time.Duration
	CompactionTimeout time.Duration
}

func DefaultLimits() Limits {
	return Limits{QueueCapacity: 64, MaxModelCalls: 8, MaxToolCalls: 32, MaxCompactions: 2, ToolTimeout: time.Minute, ApprovalTimeout: 5 * time.Minute, CompactionTimeout: time.Minute}
}

type Agent struct {
	executionMu sync.Mutex
	session     *Session
	context     *Context
	inputMu     sync.Mutex
	running     bool
	done        chan struct{}
	temporary   bool
	inputQueue  *Queue[InputMessage]
	queues      map[string]*Queue[InputMessage]
	commands    chan agentCommand
	modelSlot   chan struct{}
	toolSlot    chan struct{}

	id                string
	mu                sync.RWMutex
	policy            ToolPolicy
	policyGeneration  uint64
	hasToolPolicy     bool
	models            map[string]Binding
	modelVersions     map[string]Binding
	binding           Binding
	prompt            Prompt
	tools             ToolProvider
	authorizer        ToolAuthorizer
	store             Store
	sandbox           Sandbox
	workspace         Workspace
	workspaceProvider WorkspaceProvider
	workspaceResolver WorkspaceResolver
	mode              CompactionMode
	compactor         Compactor
	labels            labels
	artifacts         ArtifactStore
	inlineBytes       int
	limits            Limits
	stream            bool
}
type Option func(*Agent) error

func New(binding Binding, options ...Option) (*Agent, error) {
	a := &Agent{id: newID(), binding: binding, models: make(map[string]Binding), modelVersions: make(map[string]Binding), store: NewMemoryStore(), workspaceResolver: DefaultWorkspaceResolver{}, labels: make(labels), artifacts: NewMemoryArtifactStore(), inlineBytes: 32 << 10, limits: DefaultLimits(), policy: ToolPolicy{Available: []string{"*"}, AlwaysLoaded: []string{"*"}, Default: Ask}}
	for _, option := range options {
		if option == nil {
			return nil, ErrConfig
		}
		if err := option(a); err != nil {
			return nil, err
		}
	}
	if !a.hasToolPolicy && a.authorizer == nil {
		a.policy.Default = Deny
	}
	if a.prompt == nil || a.store == nil || binding.Model.ID == "" || binding.Client == nil || a.mode > CompactionLocalAsync || a.limits.QueueCapacity < 1 || a.limits.MaxModelCalls < 1 || a.limits.MaxToolCalls < 1 || a.limits.MaxCompactions < 1 || a.limits.ToolTimeout <= 0 || a.limits.ApprovalTimeout <= 0 || a.limits.CompactionTimeout <= 0 {
		return nil, ErrConfig
	}
	a.models[binding.Model.ID] = binding
	a.modelVersions[binding.Model.ID+"\x00"+binding.Model.Revision] = binding
	for _, model := range a.modelVersions {
		if model.Client == nil || model.Model.MaxOutputTokens < 0 || model.Model.Context < 0 || model.Model.MaxInputTokens < 0 || (model.Model.Context > 0 && model.Model.MaxOutputTokens >= model.Model.Context) {
			return nil, ErrConfig
		}
	}
	if a.mode == CompactionProvider && !binding.Model.SupportsCompaction {
		return nil, ErrUnsupportedCapability
	}
	a.commands = make(chan agentCommand)
	a.inputQueue = NewQueue[InputMessage](a.limits.QueueCapacity)
	a.queues = make(map[string]*Queue[InputMessage])
	a.modelSlot = make(chan struct{}, 1)
	a.toolSlot = make(chan struct{}, 1)
	return a, nil
}
func NewAgent(binding Binding, options ...Option) (*Agent, error) { return New(binding, options...) }
func WithPrompt(prompt Prompt) Option                             { return func(a *Agent) error { a.prompt = prompt; return nil } }
func WithModels(bindings ...Binding) Option {
	return func(a *Agent) error {
		for _, binding := range bindings {
			if binding.Model.ID == "" {
				return ErrConfig
			}
			key := binding.Model.ID + "\x00" + binding.Model.Revision
			if _, ok := a.modelVersions[key]; ok {
				return ErrConflict
			}
			a.models[binding.Model.ID] = binding
			a.modelVersions[key] = binding
		}
		return nil
	}
}
func WithToolProvider(provider ToolProvider) Option {
	return func(a *Agent) error { a.tools = provider; return nil }
}
func WithToolPolicy(policy ToolPolicy) Option {
	return func(a *Agent) error {
		if policy.Default > Deny {
			return ErrConfig
		}
		a.policy = copyPolicy(policy)
		a.hasToolPolicy = true
		return nil
	}
}
func WithAuthorizer(authorizer ToolAuthorizer) Option {
	return func(a *Agent) error { a.authorizer = authorizer; return nil }
}
func WithStore(store Store) Option { return func(a *Agent) error { a.store = store; return nil } }
func WithSandbox(box Sandbox) Option {
	return func(a *Agent) error {
		if box == nil {
			return ErrConfig
		}
		a.sandbox = box
		return nil
	}
}
func WithWorkspace(workspace Workspace) Option {
	return func(a *Agent) error { a.workspace = clone(workspace); return nil }
}
func WithWorkspaceProvider(provider WorkspaceProvider) Option {
	return func(a *Agent) error { a.workspaceProvider = provider; return nil }
}
func WithWorkspaceResolver(resolver WorkspaceResolver) Option {
	return func(a *Agent) error {
		if resolver == nil {
			return ErrConfig
		}
		a.workspaceResolver = resolver
		return nil
	}
}
func WithCompactionMode(mode CompactionMode) Option {
	return func(a *Agent) error { a.mode = mode; return nil }
}
func WithCompactor(compactor Compactor) Option {
	return func(a *Agent) error { a.compactor = compactor; return nil }
}
func WithLabels(renderers map[string]LabelRenderer) Option {
	return func(a *Agent) error {
		for name, renderer := range renderers {
			if name == "" || renderer == nil {
				return ErrConfig
			}
			a.labels[name] = renderer
		}
		return nil
	}
}
func WithDefaultLabelRenderer(renderer LabelRenderer) Option {
	return func(a *Agent) error {
		if renderer == nil {
			return ErrConfig
		}
		a.labels[""] = renderer
		return nil
	}
}
func WithOffload(store ArtifactStore, inlineBytes int) Option {
	return func(a *Agent) error {
		if store == nil || inlineBytes < 1 {
			return ErrConfig
		}
		a.artifacts = store
		a.inlineBytes = inlineBytes
		return nil
	}
}
func WithLimits(limits Limits) Option { return func(a *Agent) error { a.limits = limits; return nil } }
func WithStreaming(enabled bool) Option {
	return func(a *Agent) error { a.stream = enabled; return nil }
}
func (a *Agent) UpdateToolPolicy(policy ToolPolicy) error {
	if policy.Default > Deny {
		return ErrConfig
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.policy = copyPolicy(policy)
	a.policyGeneration++
	return nil
}
func (a *Agent) toolPolicy() ToolPolicy {
	a.mu.RLock()
	defer a.mu.RUnlock()
	policy := copyPolicy(a.policy)
	policy.Revision = fmt.Sprintf("%s/%d", policy.Revision, a.policyGeneration)
	return policy
}
func (a *Agent) model(name, revision string) (Binding, error) {
	binding, ok := a.models[name]
	if revision != "" {
		binding, ok = a.modelVersions[name+"\x00"+revision]
	}
	if !ok {
		return Binding{}, ErrModelBindingUnavailable
	}
	return binding, nil
}

type sessionOptions struct {
	modelID   string
	workspace *Workspace
}
type SessionOption func(*sessionOptions) error

func WithSessionModel(modelID string) SessionOption {
	return func(options *sessionOptions) error { options.modelID = modelID; return nil }
}
func WithSessionWorkspace(workspace Workspace) SessionOption {
	return func(options *sessionOptions) error { value := clone(workspace); options.workspace = &value; return nil }
}
func (a *Agent) initializeSession(ctx context.Context, options ...SessionOption) (*Agent, error) {
	checkpoint, err := a.newSession(ctx, options...)
	if err != nil {
		return nil, err
	}
	if err := a.store.Create(ctx, checkpoint); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return a.bindSession(checkpoint, false), nil
}
func (a *Agent) newSession(ctx context.Context, options ...SessionOption) (Checkpoint, error) {
	config := sessionOptions{modelID: a.binding.Model.ID}
	for _, option := range options {
		if option == nil {
			return Checkpoint{}, ErrConfig
		}
		if err := option(&config); err != nil {
			return Checkpoint{}, err
		}
	}
	binding, err := a.model(config.modelID, "")
	if err != nil {
		return Checkpoint{}, err
	}
	checkpoint := Checkpoint{ID: newID(), ModelID: binding.Model.ID, ModelRevision: binding.Model.Revision, CompactionMode: a.mode, Workspace: clone(a.workspace)}
	if config.workspace != nil {
		checkpoint.Workspace = clone(*config.workspace)
		checkpoint.WorkspaceOverride = true
	}
	if a.workspaceProvider != nil && config.workspace == nil {
		if a.sandbox == nil {
			return Checkpoint{}, ErrConfig
		}
		checkpoint.Workspace, err = a.workspaceProvider.Resolve(ctx, WorkspaceContext{AgentID: a.id, SessionID: checkpoint.ID, SandboxID: a.sandbox.ID()})
		if err != nil {
			return Checkpoint{}, err
		}
	}
	if a.sandbox != nil {
		checkpoint.WorkspaceBinding, err = a.workspaceResolver.Resolve(ctx, a.sandbox, checkpoint.Workspace)
		if err != nil {
			return Checkpoint{}, err
		}
	} else if checkpoint.Workspace.ID != "" {
		return Checkpoint{}, ErrConfig
	}
	return checkpoint, nil
}
func (a *Agent) loadSession(ctx context.Context, sessionID string) (*Agent, error) {
	checkpoint, err := a.store.Load(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	if checkpoint.ID != sessionID || validateCommit(Checkpoint{}, checkpoint) != nil {
		return nil, ErrConflict
	}
	if _, err := a.model(checkpoint.ModelID, checkpoint.ModelRevision); err != nil {
		return nil, err
	}
	if checkpoint.WorkspaceBinding.SandboxID != "" {
		if a.sandbox == nil || a.sandbox.ID() != checkpoint.WorkspaceBinding.SandboxID {
			return nil, ErrConfig
		}
		binding, err := a.workspaceResolver.Resolve(ctx, a.sandbox, checkpoint.Workspace)
		if err != nil {
			return nil, err
		}
		if checkpoint.WorkspaceBinding.SandboxGeneration != "" && checkpoint.WorkspaceBinding.SandboxGeneration != binding.SandboxGeneration {
			return nil, ErrConflict
		}
		checkpoint.WorkspaceBinding = binding
	}
	return a.bindSession(checkpoint, false), nil
}

// Chat uses temporary session state and performs no Store reads or writes.
// The Agent's current session, context and pending inputs are restored when
// Chat returns, so later Run calls continue the persistent session.
func (a *Agent) Chat(ctx context.Context, message Message) (Checkpoint, error) {
	if !a.executionMu.TryLock() {
		return Checkpoint{}, ErrSessionBusy
	}
	defer a.executionMu.Unlock()
	a.mu.RLock()
	savedSession, savedContext, savedTemporary, savedQueue := a.session, a.context, a.temporary, a.inputQueue
	a.mu.RUnlock()
	prepared := false
	err := a.executeLocked(ctx, SourceFunc(func(ctx context.Context, input InputWriter) error {
		_, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: message}})
		return err
	}), nil, func() error {
		checkpoint, err := a.newSession(ctx)
		if err != nil {
			return err
		}
		a.bindSession(checkpoint, true)
		prepared = true
		return nil
	})
	if !prepared {
		return Checkpoint{}, err
	}
	result, checkpointErr := a.Checkpoint(context.WithoutCancel(ctx))
	a.mu.Lock()
	a.session, a.context, a.temporary, a.inputQueue = savedSession, savedContext, savedTemporary, savedQueue
	a.mu.Unlock()
	if err != nil {
		return result, err
	}
	return result, checkpointErr
}
func (a *Agent) bindSession(checkpoint Checkpoint, temporary bool) *Agent {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !temporary {
		for id, queue := range a.queues {
			if len(queue.Items()) == 0 {
				delete(a.queues, id)
			}
		}
	}
	wasUnbound := a.session == nil
	a.session = &Session{checkpoint: clone(checkpoint)}
	a.temporary = temporary
	if temporary {
		a.inputQueue = NewQueue[InputMessage](a.limits.QueueCapacity)
	} else if queue, ok := a.queues[checkpoint.ID]; ok {
		a.inputQueue = queue
	} else {
		// The queue created in New is unbound. Reuse it for the first
		// persistent session so inputs enqueued before Run are preserved.
		if wasUnbound {
			a.queues[checkpoint.ID] = a.inputQueue
		} else {
			a.inputQueue = NewQueue[InputMessage](a.limits.QueueCapacity)
			a.queues[checkpoint.ID] = a.inputQueue
		}
	}
	a.context = NewContext(a.compactor)
	a.context.state = clone(checkpoint.Context)
	a.context.labels = a.labels
	return a
}

// RunWithSession explicitly restores an existing session before running the Agent.
func (a *Agent) RunWithSession(ctx context.Context, sessionID string, source Source, dispatch Dispatch) error {
	return a.execute(ctx, source, dispatch, func() error { _, err := a.loadSession(ctx, sessionID); return err })
}

// NewSession creates and selects a persistent session without running a Source.
// The returned session can be started with Run or RunWithSession.
func (a *Agent) NewSession(ctx context.Context, options ...SessionOption) (SessionID, error) {
	if !a.executionMu.TryLock() {
		return "", ErrSessionBusy
	}
	defer a.executionMu.Unlock()
	a.mu.RLock()
	running := a.running
	a.mu.RUnlock()
	if running {
		return "", ErrSessionBusy
	}
	session, err := a.initializeSession(ctx, options...)
	if err != nil {
		return "", err
	}
	return session.SessionID(), nil
}

func (s *Agent) ID() string { return s.id }
func (s *Agent) SessionID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.session == nil {
		return ""
	}
	return s.session.checkpoint.ID
}
func (s *Agent) Checkpoint(ctx context.Context) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.session == nil {
		return Checkpoint{}, ErrNotFound
	}
	return clone(s.session.checkpoint), nil
}
func (s *Agent) Events(ctx context.Context, after uint64, limit int) ([]Event, error) {
	s.mu.RLock()
	temporary := s.temporary
	sessionID := ""
	if s.session != nil {
		sessionID = s.session.checkpoint.ID
	}
	s.mu.RUnlock()
	if temporary {
		return nil, ErrUnsupportedCapability
	}
	if sessionID == "" {
		return nil, ErrNotFound
	}
	return s.store.Events(ctx, sessionID, after, limit)
}
func (s *Agent) command(ctx context.Context, command agentCommand) error {
	s.mu.RLock()
	running, done := s.running, s.done
	s.mu.RUnlock()
	if !running {
		return ErrSessionNotRunning
	}
	command.reply = make(chan error, 1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return ErrSessionNotRunning
	case s.commands <- command:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return ErrSessionNotRunning
	case err := <-command.reply:
		return err
	}
}
func (s *Agent) ReplacePending(ctx context.Context, messageID string, message Message) error {
	return s.command(ctx, agentCommand{kind: "replace", id: messageID, message: clone(message)})
}
func (s *Agent) CancelPending(ctx context.Context, messageID string) error {
	return s.command(ctx, agentCommand{kind: "cancel_input", id: messageID})
}
func (s *Agent) CancelTurn(ctx context.Context, turnID string) error {
	return s.command(ctx, agentCommand{kind: "cancel_turn", id: turnID})
}
func (s *Agent) ResolveApproval(ctx context.Context, decision ApprovalDecision) error {
	return s.command(ctx, agentCommand{kind: "approval", approval: decision})
}
func (s *Agent) ReportToolResult(ctx context.Context, report ToolReport) error {
	return s.command(ctx, agentCommand{kind: "report", report: clone(report)})
}
