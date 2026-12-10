package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

func pendingExecution(turn *Turn) int {
	for i, execution := range turn.Executions {
		if execution.Status == "pending" || execution.Status == "approved" {
			return i
		}
	}
	return -1
}
func (r *agentLoop) nextTool() error {
	turn := r.active()
	index := pendingExecution(turn)
	if index < 0 {
		return r.completeBatch()
	}
	if index >= r.agent.limits.MaxToolCalls {
		return r.finish(Failed, ErrCallLimit)
	}
	execution := clone(turn.Executions[index])
	policy := r.agent.toolPolicy()
	state := clone(r.state)
	agent := r.agent
	resolve := ToolResolveContext{SessionID: state.ID, TurnID: turn.ID, AgentRevision: policy.Revision, Workspace: WorkspaceSnapshot{Binding: turn.Workspace}, Loaded: clone(state.Loaded), Model: r.binding.Model, Artifacts: len(state.Artifacts) > 0 || needsArtifacts(state.Context, agent.inlineBytes)}
	r.launch("authorize", r.prepSlot, func(ctx context.Context) taskResult {
		if agent.sandbox != nil {
			workspace := clone(state.Workspace)
			if agent.workspaceProvider != nil && !state.WorkspaceOverride {
				value, err := agent.workspaceProvider.Resolve(ctx, WorkspaceContext{AgentID: agent.id, SessionID: state.ID, SandboxID: agent.sandbox.ID()})
				if err != nil {
					return taskResult{decision: Deny, err: err}
				}
				workspace = value
			}
			bound, err := agent.workspaceResolver.Resolve(ctx, agent.sandbox, workspace)
			if err != nil {
				return taskResult{decision: Deny, err: err}
			}
			if !sameJSON(bound, turn.Workspace) {
				return taskResult{decision: Deny, err: ErrToolUnavailable}
			}
		}
		current, err := agent.resolveTools(ctx, resolve, policy)
		if err != nil {
			return taskResult{err: err}
		}
		spec, ok := current.find(execution.Call.Name)
		if !ok || spec.Version != execution.ToolVersion {
			return taskResult{decision: Deny, err: ErrToolUnavailable}
		}
		var args map[string]json.RawMessage
		if err := json.Unmarshal([]byte(execution.Call.Arguments), &args); err != nil || args == nil {
			return taskResult{decision: Deny, err: ErrInput}
		}
		if err := validateArguments([]byte(execution.Call.Arguments)); err != nil {
			return taskResult{decision: Deny, err: err}
		}
		if spec.Validate != nil {
			if err := spec.Validate(json.RawMessage(execution.Call.Arguments)); err != nil {
				return taskResult{decision: Deny, err: err}
			}
		}
		decision := policy.authorize(execution.Call)
		if execution.Call.Name == ReadArtifact && hasArtifact(state, args["id"]) {
			internal := copyPolicy(policy)
			internal.Default = Allow
			decision = internal.authorize(execution.Call)
		}
		if execution.Call.Name == ReadArtifact && !hasArtifact(state, args["id"]) {
			return taskResult{decision: Deny, err: ErrToolDenied}
		}
		if agent.authorizer != nil && decision != Deny {
			decision, err = agent.authorizer.Authorize(ctx, ToolAuthorization{CallContext: CallContext{SessionID: state.ID, TurnID: state.ActiveTurnID, CallID: execution.Call.ID, ExecutionID: execution.ID, Sandbox: agent.sandbox, Workspace: clone(turn.Workspace)}, Call: execution.Call, ToolVersion: spec.Version, PolicyRevision: policy.Revision})
		}
		if decision == Ask && execution.Approval != nil && execution.Approval.Decision != nil && *execution.Approval.Decision == Allow && execution.Approval.PolicyRevision == policy.Revision {
			decision = Allow
		}
		return taskResult{decision: decision, err: err, policyRevision: policy.Revision}
	})
	return nil
}
func hasArtifact(state Checkpoint, raw json.RawMessage) bool {
	var key string
	if json.Unmarshal(raw, &key) != nil {
		return false
	}
	for _, ref := range state.Artifacts {
		if ref.ID == key {
			return true
		}
	}
	for _, entry := range state.Context.Entries {
		for _, ref := range entry.References {
			if ref.ID == key {
				return true
			}
		}
		for _, message := range entry.Messages {
			for _, ref := range message.References {
				if ref.ID == key {
					return true
				}
			}
		}
	}
	return false
}
func (r *agentLoop) acceptAuthorization(result taskResult) error {
	if result.policyRevision != "" && result.policyRevision != r.agent.toolPolicy().Revision {
		return nil
	}
	turn := r.active()
	index := pendingExecution(turn)
	if index < 0 {
		return ErrConflict
	}
	if result.err != nil || result.decision == Deny {
		detail := ErrToolDenied.Error()
		if result.err != nil {
			detail = result.err.Error()
		}
		return r.recordTool(index, Output{Text: detail, IsError: true}, "denied")
	}
	if result.decision == Ask {
		if approval := turn.Executions[index].Approval; approval != nil && approval.Decision != nil {
			// A decided Approval is immutable; a policy change since the
			// decision invalidates it instead of asking again.
			return r.recordTool(index, Output{Text: ErrApprovalStale.Error(), IsError: true}, "denied")
		}
		next := clone(r.state)
		current := &next.Turns[len(next.Turns)-1]
		current.Status = WaitingApproval
		execution := &current.Executions[index]
		execution.Status = "waiting_approval"
		execution.Approval = &Approval{ID: newID(), Expires: time.Now().Add(r.agent.limits.ApprovalTimeout), PolicyRevision: r.agent.toolPolicy().Revision}
		return r.commit(next, "ApprovalRequested", execution.Approval.ID, nil)
	}
	if result.decision != Allow {
		return r.finish(Failed, ErrConfig)
	}
	execution := clone(turn.Executions[index])
	spec, ok := r.tools.find(execution.Call.Name)
	if !ok || spec.Version != execution.ToolVersion {
		return r.recordTool(index, Output{Text: ErrToolUnavailable.Error(), IsError: true}, "unavailable")
	}
	next := clone(r.state)
	next.Turns[len(next.Turns)-1].Executions[index].Status = "running"
	if err := r.commit(next, "ToolStarted", execution.ID, nil); err != nil {
		return err
	}
	callContext := CallContext{SessionID: r.state.ID, TurnID: turn.ID, CallID: execution.Call.ID, ExecutionID: execution.ID, Sandbox: r.agent.sandbox, Workspace: clone(turn.Workspace)}
	agent := r.agent
	state := clone(r.state)
	r.launch("tool", r.agent.toolSlot, func(parent context.Context) taskResult {
		ctx, cancel := context.WithTimeout(parent, agent.limits.ToolTimeout)
		defer cancel()
		if agent.toolPolicy().Revision != result.policyRevision {
			return taskResult{executionID: execution.ID, output: Output{Text: "Tool policy changed before execution. Request the operation again.", IsError: true}}
		}
		if execution.Call.Name == LoadTools {
			result := agent.loadTools(ctx, state, execution.Call)
			result.executionID = execution.ID
			return result
		}
		output, err := spec.Run(ctx, callContext, json.RawMessage(execution.Call.Arguments))
		return taskResult{output: output, err: err, executionID: execution.ID}
	})
	return nil
}
func (a *Agent) loadTools(ctx context.Context, state Checkpoint, call ToolCall) taskResult {
	var input struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &input); err != nil || len(input.Names) == 0 {
		return taskResult{output: Output{Text: ErrInput.Error(), IsError: true}}
	}
	policy := a.toolPolicy()
	loaded := clone(state.Loaded)
	for _, name := range input.Names {
		if !policy.permits(name) {
			return taskResult{output: Output{Text: ErrToolDenied.Error(), IsError: true}}
		}
		loaded = append(loaded, ToolSelection{Name: name})
	}
	turn := state.Turns[len(state.Turns)-1]
	binding, err := a.model(turn.ModelID, turn.ModelRevision)
	if err != nil {
		return taskResult{err: err}
	}
	tools, err := a.resolveTools(ctx, ToolResolveContext{SessionID: state.ID, TurnID: turn.ID, AgentRevision: policy.Revision, Workspace: WorkspaceSnapshot{Binding: turn.Workspace}, Loaded: loaded, Model: binding.Model}, policy)
	if err != nil {
		return taskResult{output: Output{Text: err.Error(), IsError: true}}
	}
	for _, name := range input.Names {
		spec, ok := tools.find(name)
		if !ok {
			return taskResult{output: Output{Text: fmt.Sprintf("%s: %v", name, ErrToolUnavailable), IsError: true}}
		}
		if !slices.ContainsFunc(state.Loaded, func(selection ToolSelection) bool { return selection.Name == name }) {
			state.Loaded = append(state.Loaded, ToolSelection{Name: name, Version: spec.Version})
		}
	}
	return taskResult{output: Output{Text: "Tools selected for the next request."}, loaded: state.Loaded}
}
func (r *agentLoop) acceptTool(result taskResult) error {
	turn := r.active()
	index := -1
	for i, execution := range turn.Executions {
		if execution.Status == "running" {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrConflict
	}
	if result.err != nil {
		if err := r.recordTool(index, Output{Text: ErrExecutionUnknown.Error(), IsError: true}, "unknown"); err != nil {
			return err
		}
		return r.finish(Failed, ErrExecutionUnknown)
	}
	if result.output.Deferred {
		next := clone(r.state)
		current := &next.Turns[len(next.Turns)-1]
		current.Status = WaitingToolResult
		current.Executions[index].Status = "waiting_result"
		expires := time.Now().Add(r.agent.limits.ToolTimeout)
		current.Executions[index].Expires = &expires
		return r.commit(next, "ToolWaiting", current.Executions[index].ID, nil)
	}
	if result.loaded != nil {
		next := clone(r.state)
		next.Loaded = clone(result.loaded)
		return r.recordToolState(next, index, result.output, "completed")
	}
	return r.recordTool(index, result.output, "completed")
}
func (r *agentLoop) recordTool(index int, output Output, status string) error {
	return r.recordToolState(clone(r.state), index, output, status)
}
func (r *agentLoop) recordToolState(next Checkpoint, index int, output Output, status string) error {
	turn := &next.Turns[len(next.Turns)-1]
	execution := &turn.Executions[index]
	execution.Status = status
	execution.Output = clone(&output)
	turn.Status = ExecutingTools
	message := Message{ID: newID(), Role: Tools, Content: output.Text, ReplyTo: execution.Call.ID, IsError: output.IsError}
	turn.Messages = append(turn.Messages, message)
	return r.commit(next, "ToolFinished", execution.ID, &message)
}
func (r *agentLoop) completeBatch() error {
	turn := r.active()
	if len(turn.ModelCalls) == 0 {
		return r.finish(Failed, ErrConflict)
	}
	callID := turn.ModelCalls[len(turn.ModelCalls)-1].ID
	var messages []Message
	for _, message := range turn.Messages {
		if len(message.Calls) > 0 {
			first := message.Calls[0].ID
			for _, execution := range turn.Executions {
				if execution.ModelCallID == callID && execution.Call.ID == first {
					messages = append(messages, message)
				}
			}
		}
	}
	for _, execution := range turn.Executions {
		if execution.ModelCallID != callID {
			continue
		}
		if execution.Output == nil {
			return nil
		}
		for _, message := range turn.Messages {
			if message.ReplyTo == execution.Call.ID {
				messages = append(messages, message)
				break
			}
		}
	}
	if len(messages) == 0 {
		return r.finish(Failed, ErrConflict)
	}
	next := clone(r.state)
	next.Context.Version++
	next.Context.Entries = append(next.Context.Entries, ContextEntry{ID: callID, TurnID: turn.ID, Messages: messages})
	next.Turns[len(next.Turns)-1].Status = Preparing
	return r.commit(next, "ToolBatchCompleted", "", nil)
}
func (r *agentLoop) control(command agentCommand) error {
	switch command.kind {
	case "replace":
		if command.message.Role != User || len(command.message.Calls) > 0 || command.message.ReplyTo != "" {
			return ErrInput
		}
		for _, item := range r.agent.inputQueue.Items() {
			if item.ID == command.id {
				item.Value.Message = clone(command.message)
				return r.agent.inputQueue.Replace(command.id, item.Value)
			}
		}
		return ErrMessageNotPending
	case "cancel_input":
		var found *QueuedMessage
		for _, item := range r.agent.inputQueue.Items() {
			if item.ID == command.id {
				value := item
				found = &value
			}
		}
		if found == nil {
			return ErrMessageNotPending
		}
		next := clone(r.state)
		next.CancelledInputs = append(next.CancelledInputs, command.id)
		if err := r.commit(next, "InputCancelled", command.id, nil); err != nil {
			return err
		}
		_, err := r.agent.inputQueue.Remove(command.id)
		if err != nil {
			return err
		}
		return r.ack(found.Value.Ack)
	case "cancel_turn":
		if r.state.ActiveTurnID != command.id {
			return ErrNotFound
		}
		return r.finish(Interrupted, context.Canceled)
	case "approval":
		return r.approve(command.approval)
	case "report":
		return r.report(command.report)
	}
	return ErrInput
}
func (r *agentLoop) approve(decision ApprovalDecision) error {
	if decision.Decision != Allow && decision.Decision != Deny {
		return ErrInput
	}
	for ti, turn := range r.state.Turns {
		for ei, execution := range turn.Executions {
			if execution.Approval == nil || execution.Approval.ID != decision.ID {
				continue
			}
			if execution.Approval.Decision != nil {
				if *execution.Approval.Decision == decision.Decision {
					return nil
				}
				return ErrConflict
			}
			if turn.ID != r.state.ActiveTurnID || turn.Status != WaitingApproval {
				return ErrConflict
			}
			if time.Now().After(execution.Approval.Expires) {
				decision.Decision = Deny
			}
			next := clone(r.state)
			updated := &next.Turns[ti]
			updated.Executions[ei].Approval.Decision = &decision.Decision
			updated.Executions[ei].Status = "approved"
			updated.Status = ExecutingTools
			if decision.Decision == Deny {
				output := Output{Text: ErrToolDenied.Error(), IsError: true}
				updated.Executions[ei].Status = "denied"
				updated.Executions[ei].Output = &output
				updated.Messages = append(updated.Messages, Message{ID: newID(), Role: Tools, Content: output.Text, ReplyTo: execution.Call.ID, IsError: true})
			}
			if err := r.commit(next, "ApprovalResolved", decision.ID, nil); err != nil {
				return err
			}
			return nil
		}
	}
	return ErrNotFound
}
func (r *agentLoop) report(report ToolReport) error {
	if report.Output.Deferred {
		return ErrInput
	}
	for _, turn := range r.state.Turns {
		if turn.ID != report.TurnID {
			continue
		}
		for i, execution := range turn.Executions {
			if execution.ID != report.ExecutionID || (report.CallID != "" && execution.Call.ID != report.CallID) {
				continue
			}
			if execution.Output != nil && !(turn.terminal() && execution.Status == "unknown") {
				a, _ := json.Marshal(execution.Output)
				b, _ := json.Marshal(report.Output)
				if string(a) == string(b) {
					return nil
				}
				return ErrConflict
			}
			if turn.ID != r.state.ActiveTurnID || (execution.Status != "waiting_result" && execution.Status != "unknown") {
				if !turn.terminal() || execution.Status != "unknown" {
					return ErrConflict
				}
				report.CallID = execution.Call.ID
				for _, old := range r.state.Reports {
					if old.ExecutionID == report.ExecutionID {
						a, _ := json.Marshal(old)
						b, _ := json.Marshal(report)
						if string(a) == string(b) {
							return nil
						}
						return ErrConflict
					}
				}
				next := clone(r.state)
				next.Reports = append(next.Reports, report)
				return r.commit(next, "ToolResultReconciled", execution.ID, nil)
			}
			if report.Output.Deferred {
				return ErrInput
			}
			return r.recordTool(i, report.Output, "completed")
		}
	}
	return ErrNotFound
}
func (r *agentLoop) expire() error {
	turn := r.active()
	if turn == nil {
		return nil
	}
	for _, execution := range turn.Executions {
		if (execution.Status == "waiting_result" || execution.Status == "unknown") && execution.Expires != nil && time.Now().After(*execution.Expires) {
			return r.finish(Failed, ErrExecutionUnknown)
		}
		if execution.Approval != nil && execution.Approval.Decision == nil && time.Now().After(execution.Approval.Expires) {
			return r.approve(ApprovalDecision{ID: execution.Approval.ID, Decision: Deny})
		}
	}
	return nil
}
func (r *agentLoop) restore() error {
	turn := r.active()
	if turn == nil {
		return nil
	}
	binding, err := r.agent.model(turn.ModelID, turn.ModelRevision)
	if err != nil {
		return err
	}
	r.binding = binding
	next := clone(r.state)
	active := &next.Turns[len(next.Turns)-1]
	for i := range active.Executions {
		if active.Executions[i].Status == "running" {
			active.Executions[i].Status = "unknown"
			expires := time.Now().Add(r.agent.limits.ToolTimeout)
			active.Executions[i].Expires = &expires
			active.Status = WaitingToolResult
		}
	}
	if active.Status == Generating {
		return r.finish(Failed, ErrExecutionUnknown)
	}
	if active.Status == Compacting {
		active.Status = Preparing
	}
	policy := r.agent.toolPolicy()
	r.tools, err = r.agent.resolveTools(r.ctx, ToolResolveContext{SessionID: next.ID, TurnID: active.ID, AgentRevision: policy.Revision, Workspace: WorkspaceSnapshot{Binding: active.Workspace}, Loaded: next.Loaded, Model: binding.Model}, policy)
	if err != nil {
		return err
	}
	return r.commit(next, "SessionRestored", "", nil)
}
