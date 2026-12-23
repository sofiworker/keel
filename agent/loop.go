package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

type taskResult struct {
	kind           string
	turnID         string
	opID           string
	err            error
	prepared       *turnPreparation
	response       Response
	output         Output
	decision       Decision
	candidate      CompactionCandidate
	update         *ContextUpdate
	loaded         []ToolSelection
	executionID    string
	policyRevision string
	modelCallID    string
	delta          *Delta
}
type turnPreparation struct {
	prompt          SystemPrompt
	workspace       WorkspaceSnapshot
	workspaceConfig Workspace
	tools           ToolSnapshot
	policy          ToolPolicy
	context         ContextState
	request         PreparedRequest
	binding         Binding
}
type agentLoop struct {
	agent              *Agent
	ctx                context.Context
	state              Checkpoint
	context            *Context
	workers            sync.WaitGroup
	results            chan taskResult
	sourceDone         chan error
	sourceFinished     bool
	sourceErr          error
	ackPending         int
	delivery           *notificationBuffer
	deliveryErr        error
	dispatch           bool
	busy               bool
	opID               string
	cancel             context.CancelFunc
	tools              ToolSnapshot
	binding            Binding
	prepared           PreparedRequest
	compactionBusy     bool
	compactions        int
	compactionErr      error
	compactionWaitHard bool
	batchImmediate     map[string]bool
	prepSlot           chan struct{}
}

func newAgentLoop(s *Agent, state Checkpoint, ctx context.Context) *agentLoop {
	c := s.context
	c.state = clone(state.Context)
	c.labels = s.labels
	return &agentLoop{agent: s, state: state, ctx: ctx, context: c, results: make(chan taskResult, 32), sourceDone: make(chan error, 1), delivery: newNotificationBuffer(s.limits.QueueCapacity), batchImmediate: make(map[string]bool), prepSlot: make(chan struct{}, 1)}
}
func (r *agentLoop) active() *Turn {
	for i := range r.state.Turns {
		if r.state.Turns[i].ID == r.state.ActiveTurnID {
			return &r.state.Turns[i]
		}
	}
	return nil
}
func (r *agentLoop) launch(kind string, slot chan struct{}, action func(context.Context) taskResult) {
	turnID := r.state.ActiveTurnID
	callID := ""
	if kind == "model" && r.active() != nil && len(r.active().ModelCalls) > 0 {
		callID = r.active().ModelCalls[len(r.active().ModelCalls)-1].ID
	}
	operation := newID()
	taskCtx, cancel := context.WithCancel(r.ctx)
	r.cancel = cancel
	r.opID = operation
	r.busy = true
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		defer cancel()
		result := taskResult{err: taskCtx.Err()}
		select {
		case slot <- struct{}{}:
			result = runTask(taskCtx, action)
			<-slot
		case <-taskCtx.Done():
			result.err = taskCtx.Err()
		}
		result.kind = kind
		result.turnID = turnID
		result.opID = operation
		result.modelCallID = callID
		select {
		case r.results <- result:
		case <-r.ctx.Done():
		}
	}()
}

func runTask(ctx context.Context, action func(context.Context) taskResult) (result taskResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = taskResult{err: fmt.Errorf("extension panic: %v", recovered)}
		}
	}()
	return action(ctx)
}
func (r *agentLoop) run() error {
	if err := r.restore(); err != nil {
		return err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := r.ctx.Err(); err != nil {
			return r.cancelRun(err)
		}
		changed := r.agent.inputQueue.Changed()
		if err := r.interruptImmediate(); err != nil {
			return err
		}
		if !r.busy {
			if r.active() == nil {
				item, ok := r.agent.inputQueue.TryDequeue()
				if ok {
					if err := r.startTurn(item); err != nil {
						return err
					}
					continue
				}
				if r.sourceFinished && r.agent.inputQueue.Drained() && !r.compactionBusy && r.ackPending == 0 {
					return r.sourceErr
				}
			} else if err := r.advance(); err != nil {
				return err
			}
		}
		select {
		case <-r.ctx.Done():
			return r.cancelRun(r.ctx.Err())
		case <-changed:
		case err := <-r.sourceDone:
			r.sourceFinished = true
			r.sourceErr = errors.Join(r.sourceErr, err)
		case command := <-r.agent.commands:
			if err := r.ctx.Err(); err != nil {
				command.reply <- err
				return r.cancelRun(err)
			}
			err := r.control(command)
			command.reply <- err
			if errors.Is(err, ErrCheckpoint) {
				return err
			}
		case result := <-r.results:
			if err := r.ctx.Err(); err != nil {
				return r.cancelRun(err)
			}
			if result.kind == "compact" || result.kind == "compact_update" {
				if err := r.acceptCompaction(result); err != nil {
					return err
				}
				continue
			}
			if result.kind == "delta" {
				if result.turnID == r.state.ActiveTurnID {
					r.publish(Notification{Delta: clone(result.delta)})
				}
				continue
			}
			if result.kind == "ack" {
				r.ackPending--
				r.sourceErr = errors.Join(r.sourceErr, result.err)
				continue
			}
			if result.opID != r.opID || result.turnID != r.state.ActiveTurnID {
				if result.kind == "model" && result.response.Usage != nil {
					next := clone(r.state)
					next.ModelReports = append(next.ModelReports, ModelReport{TurnID: result.turnID, ModelCallID: result.modelCallID, ActualModel: result.response.ActualModel, Usage: clone(result.response.Usage), FinishReason: result.response.FinishReason})
					if err := r.commit(next, "ModelUsageReconciled", result.modelCallID, nil); err != nil {
						return err
					}
				}
				if result.kind == "tool" && result.err == nil && !result.output.Deferred {
					if err := r.report(ToolReport{TurnID: result.turnID, ExecutionID: result.executionID, Output: result.output}); err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
						return err
					}
				}
				continue
			}
			r.busy = false
			if err := r.accept(result); err != nil {
				return err
			}
		case <-ticker.C:
			if err := r.ctx.Err(); err != nil {
				return r.cancelRun(err)
			}
			if err := r.expire(); err != nil {
				return err
			}
		}
	}
}
func (r *agentLoop) startTurn(item QueuedMessage) error {
	for _, turn := range r.state.Turns {
		if turn.InputID == item.ID {
			return r.ack(item.Value.Ack)
		}
	}
	if slices.Contains(r.state.CancelledInputs, item.ID) {
		return r.ack(item.Value.Ack)
	}
	modelID := item.Value.ModelID
	if modelID == "" {
		modelID = r.state.ModelID
	}
	next := clone(r.state)
	message := clone(item.Value.Message)
	if message.ID == "" {
		message.ID = newID()
	}
	binding, err := r.agent.model(modelID, "")
	if err != nil {
		return r.rejectTurn(next, item, message, modelID, err)
	}
	turn := Turn{ID: newID(), InputID: item.ID, InputDigest: item.Value.digest, ModelID: modelID, ModelRevision: binding.Model.Revision, Status: Preparing, Started: time.Now(), Workspace: clone(next.WorkspaceBinding), Messages: []Message{message}}
	next.Turns = append(next.Turns, turn)
	next.ActiveTurnID = turn.ID
	next.Context.Version++
	next.Context.Entries = append(next.Context.Entries, ContextEntry{ID: message.ID, TurnID: turn.ID, Messages: []Message{message}})
	r.compactions = 0
	r.compactionErr = nil
	r.binding = binding
	if err := r.commit(next, "TurnStarted", "", &message); err != nil {
		return err
	}
	return r.ack(item.Value.Ack)
}

// rejectTurn records an input that cannot start as a failed Turn and
// acknowledges it, so one bad input does not stop the Run.
func (r *agentLoop) rejectTurn(next Checkpoint, item QueuedMessage, message Message, modelID string, reason error) error {
	now := time.Now()
	next.Turns = append(next.Turns, Turn{ID: newID(), InputID: item.ID, InputDigest: item.Value.digest, ModelID: modelID, Status: Failed, Started: now, Ended: &now, Failure: reason.Error(), Messages: []Message{message}})
	if err := r.commit(next, "TurnFinished", reason.Error(), nil); err != nil {
		return err
	}
	return r.ack(item.Value.Ack)
}
func (r *agentLoop) ack(ack func(context.Context) error) error {
	if ack == nil {
		return nil
	}
	r.ackPending++
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		ctx, cancel := context.WithTimeout(r.ctx, r.agent.limits.ToolTimeout)
		defer cancel()
		err := ack(ctx)
		select {
		case r.results <- taskResult{kind: "ack", err: err}:
		case <-r.ctx.Done():
		}
	}()
	return nil
}
func (r *agentLoop) advance() error {
	turn := r.active()
	if turn == nil {
		return nil
	}
	switch turn.Status {
	case Preparing:
		if r.compactionBusy && r.prepared.HardInput > 0 && r.prepared.Input.InputTokens > r.prepared.HardInput {
			return nil
		}
		r.prepareTurn()
	case Generating:
		r.generate()
	case ExecutingTools:
		return r.nextTool()
	case Compacting:
		if !r.compactionBusy {
			if r.compactionErr != nil && r.compactionWaitHard && r.compactions >= r.agent.limits.MaxCompactions {
				return r.finish(Failed, r.compactionErr)
			}
			r.compactionErr = nil
			next := clone(r.state)
			next.Turns[len(next.Turns)-1].Status = Preparing
			return r.commit(next, "TurnPreparing", "", nil)
		}
	}
	return nil
}
func (r *agentLoop) prepareTurn() {
	state := clone(r.state)
	turn := clone(*r.active())
	agent := r.agent
	compactor := agent.compactor
	binding, err := agent.model(turn.ModelID, turn.ModelRevision)
	if err != nil {
		r.launch("prepare", r.prepSlot, func(context.Context) taskResult { return taskResult{err: err} })
		return
	}
	if compactor == nil {
		compactor, _ = NewModelCompactor(binding)
	}
	r.context.compactor = compactor
	r.launch("prepare", r.prepSlot, func(ctx context.Context) taskResult {
		workspace := clone(state.Workspace)
		bound := clone(state.WorkspaceBinding)
		var err error
		if agent.sandbox != nil {
			if agent.workspaceProvider != nil && !state.WorkspaceOverride {
				workspace, err = agent.workspaceProvider.Resolve(ctx, WorkspaceContext{AgentID: agent.id, SessionID: state.ID, SandboxID: agent.sandbox.ID()})
				if err != nil {
					return taskResult{err: err}
				}
			}
			bound, err = agent.workspaceResolver.Resolve(ctx, agent.sandbox, workspace)
			if err != nil {
				return taskResult{err: err}
			}
		}
		ws := WorkspaceSnapshot{Binding: bound}
		if capabilities, ok := agent.sandbox.(SandboxCapabilities); ok {
			ws.CapabilityVersion, err = capabilities.Capabilities(ctx)
			if err != nil {
				return taskResult{err: err}
			}
		}
		prompt := turn.Prompt
		if prompt == nil {
			value, err := agent.prompt.Build(ctx, PromptContext{SessionID: state.ID, TurnID: turn.ID, Model: binding.Model, Workspace: clone(ws)})
			if err != nil {
				return taskResult{err: err}
			}
			prompt = &value
		}
		policy := agent.toolPolicy()
		tools, err := agent.resolveTools(ctx, ToolResolveContext{SessionID: state.ID, TurnID: turn.ID, AgentRevision: policy.Revision, Workspace: ws, Loaded: clone(state.Loaded), Model: binding.Model, Artifacts: len(state.Artifacts) > 0 || needsArtifacts(state.Context, agent.inlineBytes)}, policy)
		if err != nil {
			return taskResult{err: err}
		}
		contextState := clone(state.Context)
		if state.CompactionMode == CompactionProvider && !binding.Model.SupportsCompaction {
			return taskResult{err: ErrUnsupportedCapability}
		}
		if contextState.ModelID != "" && (contextState.ModelID != binding.Model.ID || contextState.ModelRevision != binding.Model.Revision) {
			if contextState.Continuation != nil {
				contextState.Entries = restoredEntries(state)
				contextState.Continuation = nil
			}
			contextState.Generation++
		}
		contextState.ModelID = binding.Model.ID
		contextState.ModelRevision = binding.Model.Revision
		contextState.Prompt = *prompt
		for i := range contextState.Entries {
			for j := range contextState.Entries[i].Messages {
				if contextState.Entries[i].Messages[j].hasMediaParts() && !binding.Model.SupportsMedia {
					return taskResult{err: ErrUnsupportedCapability}
				}
				if !binding.Model.SupportsTools {
					// Without read_artifact the model could not read offloaded content.
					continue
				}
				msg, err := offload(ctx, contextState.Entries[i].Messages[j], agent.artifacts, agent.inlineBytes)
				if err != nil {
					return taskResult{err: err}
				}
				contextState.Entries[i].Messages[j] = msg
			}
		}
		c := &Context{state: contextState, compactor: compactor, labels: agent.labels}
		prepared, err := c.BuildRequest(ctx, binding, tools.definitions(), state.CompactionMode)
		return taskResult{err: err, prepared: &turnPreparation{prompt: *prompt, workspace: ws, workspaceConfig: workspace, tools: tools, policy: policy, context: contextState, request: prepared, binding: binding}}
	})
}
func (a *Agent) resolveTools(ctx context.Context, input ToolResolveContext, policy ToolPolicy) (ToolSnapshot, error) {
	var catalog ToolSnapshot
	if a.tools != nil {
		value, err := a.tools.Resolve(ctx, clone(input))
		if err != nil {
			return catalog, err
		}
		catalog = value
	}
	if source, ok := a.sandbox.(WorkspaceToolSource); ok {
		value, err := source.Tools(ctx)
		if err != nil {
			return catalog, err
		}
		catalog.Tools = append(catalog.Tools, value.Tools...)
		catalog.Revision += "/" + value.Revision
	}
	if err := validateTools(catalog.Tools); err != nil {
		return ToolSnapshot{}, err
	}
	var selected []Spec
	for _, spec := range catalog.Tools {
		if !policy.permits(spec.Definition.Name) {
			continue
		}
		loaded := slices.Contains(policy.AlwaysLoaded, "*") || slices.Contains(policy.AlwaysLoaded, spec.Definition.Name)
		for _, selection := range input.Loaded {
			if selection.Name == spec.Definition.Name && (selection.Version == "" || selection.Version == spec.Version) {
				loaded = true
			}
		}
		if loaded {
			selected = append(selected, spec)
		}
	}
	if policy.permits(LoadTools) && len(catalog.Tools) > 0 {
		selected = append(selected, Spec{Definition: ToolDefinition{Name: LoadTools, Description: "Load tools allowed for this agent. Their schemas appear in the next model request.", InputSchema: `{"type":"object","properties":{"names":{"type":"array","items":{"type":"string"}}},"required":["names"],"additionalProperties":false}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) { return Output{}, nil }})
	}
	// Offloaded content is only readable through a tool call.
	if a.artifacts != nil && input.Artifacts && input.Model.SupportsTools {
		selected = append(selected, a.artifactTool())
	}
	if err := validateTools(selected); err != nil {
		return ToolSnapshot{}, err
	}
	if len(selected) > 0 && !input.Model.SupportsTools {
		return ToolSnapshot{}, ErrUnsupportedCapability
	}
	return ToolSnapshot{Revision: policy.Revision + "/" + catalog.Revision, Tools: selected}, nil
}
func (a *Agent) artifactTool() Spec {
	return Spec{Definition: ToolDefinition{Name: ReadArtifact, Description: "Read an offloaded artifact in byte pages. Use id, offset and limit.", InputSchema: `{"type":"object","properties":{"id":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["id","offset","limit"],"additionalProperties":false}`}, Version: "1", Run: func(ctx context.Context, _ CallContext, args json.RawMessage) (Output, error) {
		var input struct {
			ID     string
			Offset int64
			Limit  int64
		}
		if err := json.Unmarshal(args, &input); err != nil {
			return artifactError(ctx, fmt.Errorf("%w: %w", ErrInput, err))
		}
		data, err := a.artifacts.Read(ctx, input.ID, input.Offset, input.Limit)
		if err != nil {
			return artifactError(ctx, err)
		}
		return Output{Text: string(data)}, nil
	}}
}

// artifactError reports a failed read to the model as a tool result so it can
// correct its arguments. Cancellation stays a Go error because the read did
// not complete.
func artifactError(ctx context.Context, err error) (Output, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Output{}, ctxErr
	}
	return Output{Text: err.Error(), IsError: true}, nil
}
func (r *agentLoop) accept(result taskResult) error {
	switch result.kind {
	case "prepare":
		return r.acceptPreparation(result)
	case "model":
		if result.err != nil {
			return r.failCall(result.err)
		}
		return r.acceptResponse(result.response)
	case "authorize":
		return r.acceptAuthorization(result)
	case "tool":
		return r.acceptTool(result)
	case "native":
		if result.err != nil {
			return r.finish(Failed, result.err)
		}
		return r.acceptNative(result.response.Compaction)
	}
	return nil
}
func (r *agentLoop) acceptPreparation(result taskResult) error {
	if result.prepared == nil {
		return r.finish(Failed, result.err)
	}
	p := result.prepared
	if p.context.Version != r.state.Context.Version {
		return nil
	}
	if r.agent.toolPolicy().Revision != p.policy.Revision {
		return nil
	}
	r.tools = p.tools
	r.binding = p.binding
	r.prepared = p.request
	next := clone(r.state)
	turn := &next.Turns[len(next.Turns)-1]
	turn.Prompt = &p.prompt
	turn.Workspace = p.workspace.Binding
	next.WorkspaceBinding = p.workspace.Binding
	next.Workspace = clone(p.workspaceConfig)
	next.Context = p.context
	for _, entry := range next.Context.Entries {
		refs := append([]OffloadReference(nil), entry.References...)
		for _, message := range entry.Messages {
			refs = append(refs, message.References...)
		}
		for _, ref := range refs {
			if !slices.ContainsFunc(next.Artifacts, func(old OffloadReference) bool { return old.ID == ref.ID }) {
				next.Artifacts = append(next.Artifacts, ref)
			}
		}
	}
	next.Context.Version++
	if err := r.commit(next, "ContextPrepared", "", nil); err != nil {
		return err
	}
	r.prepared.Version = r.state.Context.Version
	if result.err != nil && !errors.Is(result.err, ErrContextLimit) {
		return r.finish(Failed, result.err)
	}
	needs := p.request.HardInput > 0 && p.request.Input.Known && p.request.Input.InputTokens >= p.request.HardInput*4/5
	local := r.state.CompactionMode == CompactionLocalSync || r.state.CompactionMode == CompactionLocalAsync
	if local && needs && r.compactions < r.agent.limits.MaxCompactions && !r.compactionBusy {
		if plan, ok := r.context.PlanCompaction(r.state.ActiveTurnID); ok {
			if err := r.startCompaction(plan); err != nil {
				return err
			}
			if r.state.CompactionMode == CompactionLocalSync || result.err != nil {
				r.compactionWaitHard = result.err != nil
				next := clone(r.state)
				next.Turns[len(next.Turns)-1].Status = Compacting
				return r.commit(next, "TurnCompacting", "", nil)
			}
		}
	}
	if errors.Is(result.err, ErrContextLimit) {
		if r.state.CompactionMode == CompactionProvider {
			return r.startNativeCompaction()
		}
		if r.compactionBusy {
			r.compactionWaitHard = true
			next := clone(r.state)
			next.Turns[len(next.Turns)-1].Status = Compacting
			return r.commit(next, "TurnCompacting", "", nil)
		}
		return r.finish(Failed, ErrContextLimit)
	}
	if len(r.active().ModelCalls) >= r.agent.limits.MaxModelCalls {
		return r.finish(Failed, ErrCallLimit)
	}
	next = clone(r.state)
	turn = &next.Turns[len(next.Turns)-1]
	turn.Status = Generating
	versions := make(map[string]string)
	for _, spec := range r.tools.Tools {
		versions[spec.Definition.Name] = spec.Version
	}
	turn.ModelCalls = append(turn.ModelCalls, ModelCall{ID: newID(), Status: "running", Tools: r.tools.definitions(), ToolVersions: versions, Input: p.request.Input, RequestDigest: p.request.Digest})
	return r.commit(next, "ModelCallStarted", "", nil)
}
func (r *agentLoop) generate() {
	request := clone(r.prepared.Request)
	binding := r.binding
	turnID := r.state.ActiveTurnID
	callID := r.active().ModelCalls[len(r.active().ModelCalls)-1].ID
	streaming := r.agent.stream
	r.launch("model", r.agent.modelSlot, func(ctx context.Context) taskResult {
		if !streaming {
			response, err := binding.Client.Generate(ctx, request)
			return taskResult{response: response, err: err}
		}
		client, ok := binding.Client.(StreamClient)
		if !ok {
			return taskResult{err: ErrUnsupportedCapability}
		}
		stream, err := client.Stream(ctx, request)
		if err != nil {
			return taskResult{err: err}
		}
		defer func() { _ = stream.Close() }()
		var offset int64
		for {
			delta, err := stream.Next(ctx)
			if err != nil {
				if err == io.EOF {
					err = ErrModelResponse
				}
				return taskResult{err: err}
			}
			if delta.Response != nil {
				return taskResult{response: *delta.Response}
			}
			delta.TurnID = turnID
			delta.ModelCallID = callID
			delta.Offset = offset
			offset += int64(len(delta.Content))
			select {
			case r.results <- taskResult{kind: "delta", turnID: turnID, opID: callID, delta: &delta}:
			case <-ctx.Done():
				return taskResult{err: ctx.Err()}
			}
		}
	})
}
func (r *agentLoop) acceptResponse(response Response) error {
	response = clone(response)
	if (response.FinishReason == FinishLength || response.FinishReason == FinishFiltered) && response.Message.Role == "" {
		response.Message.Role = Assistant
	}
	if response.FinishReason != FinishCompaction && response.Message.ID == "" {
		response.Message.ID = newID()
	}
	if err := r.validateResponse(response); err != nil {
		return r.failCall(err)
	}
	next := clone(r.state)
	turn := &next.Turns[len(next.Turns)-1]
	call := &turn.ModelCalls[len(turn.ModelCalls)-1]
	call.Status = "completed"
	call.ActualModel = response.ActualModel
	call.Usage = clone(response.Usage)
	call.FinishReason = response.FinishReason
	if response.Compaction != nil {
		request := clone(r.prepared.Request)
		if response.FinishReason != FinishCompaction {
			request.Messages = append(request.Messages, response.Message)
		}
		update, err := r.context.PrepareNativeUpdate(r.ctx, next.Context, request, *response.Compaction, r.binding, r.tools.definitions())
		if err != nil {
			return r.failCall(err)
		}
		next.Context = update.Next
		update.Record.ID = newID()
		next.Compactions = append(next.Compactions, update.Record)
	}
	if response.FinishReason == FinishCompaction {
		turn.Status = Preparing
		return r.commit(next, "CompactionApplied", "", nil)
	}
	message := clone(response.Message)
	if message.ID == "" {
		message.ID = newID()
	}
	turn.Messages = append(turn.Messages, message)
	if response.FinishReason == FinishStop {
		next.Context.Version++
		next.Context.Entries = append(next.Context.Entries, ContextEntry{ID: message.ID, TurnID: turn.ID, Messages: []Message{message}})
		turn.Status = Completed
		now := time.Now()
		turn.Ended = &now
		next.ActiveTurnID = ""
		return r.commit(next, "TurnFinished", "", &message)
	}
	if response.FinishReason == FinishLength || response.FinishReason == FinishFiltered {
		reason := modelFinishError(response.FinishReason)
		turn.Status = Failed
		turn.Failure = reason.Error()
		now := time.Now()
		turn.Ended = &now
		next.ActiveTurnID = ""
		return r.commit(next, "TurnFinished", turn.Failure, &message)
	}
	for _, toolCall := range message.Calls {
		spec, _ := r.tools.find(toolCall.Name)
		turn.Executions = append(turn.Executions, ToolExecution{ID: newID(), Call: toolCall, ModelCallID: call.ID, ToolVersion: spec.Version, Status: "pending"})
	}
	turn.Status = ExecutingTools
	return r.commit(next, "AssistantMessage", "", &message)
}
func (r *agentLoop) validateResponse(response Response) error {
	if response.Usage != nil && (response.Usage.Input < 0 || response.Usage.Output < 0 || response.Usage.Cache < 0 || response.Usage.CacheCreate < 0) {
		return ErrModelResponse
	}
	if response.FinishReason == FinishCompaction {
		if response.Compaction == nil || !response.Compaction.Pause {
			return ErrModelResponse
		}
		return nil
	}
	if response.Message.Role != Assistant || response.Message.ReplyTo != "" {
		return ErrModelResponse
	}
	if response.FinishReason == FinishStop && len(response.Message.Calls) == 0 {
		return nil
	}
	if (response.FinishReason == FinishLength || response.FinishReason == FinishFiltered) && len(response.Message.Calls) == 0 {
		return nil
	}
	if response.FinishReason != FinishTools || len(response.Message.Calls) == 0 {
		return ErrModelResponse
	}
	seen := make(map[string]bool)
	for _, turn := range r.state.Turns {
		for _, execution := range turn.Executions {
			seen[execution.Call.ID] = true
		}
	}
	for _, call := range response.Message.Calls {
		if call.ID == "" || seen[call.ID] || !json.Valid([]byte(call.Arguments)) {
			return ErrModelResponse
		}
		if _, ok := r.tools.find(call.Name); !ok {
			return ErrModelResponse
		}
		seen[call.ID] = true
	}
	return nil
}

func modelFinishError(reason FinishReason) error {
	switch reason {
	case FinishLength:
		return ErrModelLength
	case FinishFiltered:
		return ErrModelFiltered
	default:
		return ErrModelResponse
	}
}
func (r *agentLoop) failCall(err error) error {
	next := clone(r.state)
	turn := &next.Turns[len(next.Turns)-1]
	if len(turn.ModelCalls) > 0 {
		turn.ModelCalls[len(turn.ModelCalls)-1].Status = "failed"
	}
	if commitErr := r.commit(next, "ModelCallFailed", err.Error(), nil); commitErr != nil {
		return commitErr
	}
	return r.finish(Failed, err)
}
func (r *agentLoop) finish(status TurnStatus, reason error) error {
	return r.finishContext(r.ctx, status, reason)
}
func (r *agentLoop) finishContext(ctx context.Context, status TurnStatus, reason error) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.busy = false
	r.opID = ""
	next := clone(r.state)
	turn := &next.Turns[len(next.Turns)-1]
	turn.Status = status
	now := time.Now()
	turn.Ended = &now
	if reason != nil {
		turn.Failure = reason.Error()
	}
	for i := range turn.Executions {
		execution := &turn.Executions[i]
		if execution.Status == "running" || execution.Status == "waiting_result" {
			execution.Status = "unknown"
		}
		if execution.Approval != nil && execution.Approval.Decision == nil {
			denied := Deny
			execution.Approval.Decision = &denied
		}
	}
	for i := range turn.ModelCalls {
		if turn.ModelCalls[i].Status == "running" {
			turn.ModelCalls[i].Status = "unknown"
		}
	}
	next.ActiveTurnID = ""
	next.Context.Version++
	if status == Interrupted {
		next.Context.Generation++
	}
	return r.commitContext(ctx, next, "TurnFinished", turn.Failure, nil)
}

func (r *agentLoop) cancelRun(reason error) error {
	if r.active() == nil {
		return reason
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), 5*time.Second)
	defer cancel()
	return errors.Join(reason, r.finishContext(ctx, Interrupted, reason))
}
func (r *agentLoop) interruptImmediate() error {
	interrupt := false
	for _, item := range r.agent.inputQueue.Items() {
		if item.Priority == Immediate && !r.batchImmediate[item.ID] {
			interrupt = true
		}
	}
	if !interrupt {
		return nil
	}
	for _, item := range r.agent.inputQueue.Items() {
		if item.Priority == Immediate {
			r.batchImmediate[item.ID] = true
		}
	}
	if r.active() != nil {
		return r.finish(Interrupted, context.Canceled)
	}
	return nil
}

type agentCommand struct {
	kind     string
	id       string
	message  Message
	approval ApprovalDecision
	report   ToolReport
	reply    chan error
}

func (s *Agent) Run(ctx context.Context, source Source, dispatch Dispatch) error {
	return s.execute(ctx, source, dispatch, nil)
}
func (s *Agent) execute(ctx context.Context, source Source, dispatch Dispatch, prepare func() error) error {
	if !s.executionMu.TryLock() {
		return ErrSessionBusy
	}
	defer s.executionMu.Unlock()
	return s.executeLocked(ctx, source, dispatch, prepare)
}

// executeLocked runs the Agent; the caller must hold executionMu.
func (s *Agent) executeLocked(ctx context.Context, source Source, dispatch Dispatch, prepare func() error) error {
	s.mu.RLock()
	busy := s.running
	s.mu.RUnlock()
	if busy {
		return ErrSessionBusy
	}
	if source == nil {
		return ErrConfig
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	return s.run(ctx, source, dispatch)
}
func (s *Agent) run(ctx context.Context, source Source, dispatch Dispatch) error {
	if source == nil {
		return ErrConfig
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrSessionBusy
	}
	if s.session == nil {
		s.mu.Unlock()
		if _, err := s.initializeSession(ctx); err != nil {
			return err
		}
		s.mu.Lock()
		if s.running {
			s.mu.Unlock()
			return ErrSessionBusy
		}
	}
	s.running = true
	// Inputs left pending by a cancelled Run stay queued for this Run.
	s.inputQueue.reopen()
	s.done = make(chan struct{})
	state := clone(s.session.checkpoint)
	inputQueue := s.inputQueue
	session := s.session
	s.mu.Unlock()
	runCtx, cancel := context.WithCancel(ctx)
	sourceCtx, cancelSource := context.WithCancel(runCtx)
	defer cancelSource()
	input := agentInput{agent: s, session: session, queue: inputQueue, ctx: sourceCtx}
	r := newAgentLoop(s, state, runCtx)
	defer func() {
		cancel()
		inputQueue.Close()
		r.workers.Wait()
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()
	var dispatchDone chan error
	if dispatch != nil {
		dispatchDone = make(chan error, 1)
		go func() {
			var result error
			for {
				notification, err := r.delivery.pop(ctx)
				if err != nil {
					break
				}
				if err := dispatch.Publish(ctx, notification); err != nil {
					result = errors.Join(result, err)
				}
			}
			dispatchDone <- result
		}()
	}
	r.dispatch = dispatch != nil
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		err := runTask(sourceCtx, func(ctx context.Context) taskResult {
			defer cancelSource()
			return taskResult{err: source.Run(ctx, input)}
		}).err
		inputQueue.Close()
		select {
		case r.sourceDone <- err:
		case <-runCtx.Done():
		}
	}()
	err := r.run()
	close(s.done)
	cancel()
	r.delivery.close()
	if dispatchDone != nil {
		select {
		case deliveryErr := <-dispatchDone:
			err = errors.Join(err, deliveryErr)
		case <-ctx.Done():
			err = errors.Join(err, ctx.Err())
		}
	}
	return errors.Join(err, r.deliveryErr)
}

func (r *agentLoop) commit(next Checkpoint, kind, detail string, message *Message) error {
	return r.commitContext(r.ctx, next, kind, detail, message)
}
func (r *agentLoop) commitContext(ctx context.Context, next Checkpoint, kind, detail string, message *Message) error {
	next.EventSeq++
	event := Event{Seq: next.EventSeq, SessionID: next.ID, TurnID: next.ActiveTurnID, Kind: kind, Detail: detail, Status: next.Status(), Message: message}
	if event.TurnID == "" && len(next.Turns) > 0 {
		event.TurnID = next.Turns[len(next.Turns)-1].ID
	}
	if !r.agent.temporary {
		commit := Commit{ExpectedRevision: r.state.Revision, OperationID: newID(), Checkpoint: clone(next), Events: []Event{event}}
		revision, err := r.agent.store.Commit(ctx, next.ID, commit)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrCheckpoint, err)
		}
		next.Revision = revision
	} else {
		next.Revision++
	}
	r.state = clone(next)
	if err := r.context.Apply(ContextUpdate{ExpectedVersion: r.context.state.Version, Next: next.Context}); err != nil {
		return fmt.Errorf("%w: apply context: %w", ErrCheckpoint, err)
	}
	r.agent.mu.Lock()
	r.agent.session.checkpoint = clone(next)
	r.agent.mu.Unlock()
	r.publish(Notification{Event: &event})
	return nil
}
func (r *agentLoop) publish(notification Notification) {
	if !r.dispatch {
		return
	}
	// Only streaming deltas can be dropped; report the lag once per Run.
	if !r.delivery.push(notification) && r.deliveryErr == nil {
		r.deliveryErr = ErrDispatchLagged
	}
}
