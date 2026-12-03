package core2

import (
	"context"
	"errors"

	"github.com/sofiworker/keel/agent/id"
)

func (r *agentLoop) startCompaction(plan CompactionPlan) error {
	next := clone(r.state)
	next.Compactions = append(next.Compactions, CompactionRecord{ID: plan.ID, Status: "running", Covered: groupReferences(plan.Covered)})
	if err := r.commit(next, "CompactionStarted", plan.ID, nil); err != nil {
		return err
	}
	r.compactionBusy = true
	r.compactionErr = nil
	r.compactions++
	c := &Context{compactor: r.context.compactor}
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		ctx, cancel := context.WithTimeout(r.ctx, r.agent.limits.CompactionTimeout)
		defer cancel()
		candidate, err := c.Compact(ctx, plan)
		select {
		case r.results <- taskResult{kind: "compact", candidate: candidate, err: err, opID: plan.ID}:
		case <-r.ctx.Done():
		}
	}()
	return nil
}
func (r *agentLoop) prepareCompaction(candidate CompactionCandidate) {
	view := r.context.Snapshot()
	binding := r.binding
	tools := r.tools.definitions()
	c := &Context{labels: r.context.labels}
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		ctx, cancel := context.WithTimeout(r.ctx, r.agent.limits.CompactionTimeout)
		defer cancel()
		update, err := c.PrepareUpdate(ctx, view, candidate, binding, tools)
		select {
		case r.results <- taskResult{kind: "compact_update", candidate: candidate, update: &update, err: err, opID: candidate.Plan.ID}:
		case <-r.ctx.Done():
		}
	}()
}
func (r *agentLoop) acceptCompaction(result taskResult) error {
	if result.kind == "compact" && result.err == nil {
		r.prepareCompaction(result.candidate)
		return nil
	}
	if result.kind == "compact_update" && result.err == nil && result.update.ExpectedVersion != r.state.Context.Version {
		r.prepareCompaction(result.candidate)
		return nil
	}
	r.compactionBusy = false
	next := clone(r.state)
	index := -1
	for i, record := range next.Compactions {
		if record.ID == result.opID {
			index = i
		}
	}
	if index < 0 {
		return ErrConflict
	}
	if result.err != nil {
		next.Compactions[index].Status = "failed"
		next.Compactions[index].Result = result.candidate.Result
		r.compactionErr = result.err
		if errors.Is(result.err, ErrCompactionStale) {
			r.compactionErr = nil
		}
		return r.commit(next, "CompactionFailed", result.err.Error(), nil)
	}
	next.Context = result.update.Next
	r.compactionErr = nil
	next.Compactions[index] = result.update.Record
	return r.commit(next, "CompactionApplied", result.opID, nil)
}
func (r *agentLoop) startNativeCompaction() error {
	client, ok := r.binding.Client.(ContextCompactingClient)
	if !ok {
		return r.finish(Failed, ErrContextLimit)
	}
	if r.compactions >= r.agent.limits.MaxCompactions {
		return r.finish(Failed, ErrContextLimit)
	}
	r.compactions++
	next := clone(r.state)
	next.Turns[len(next.Turns)-1].Status = Compacting
	if err := r.commit(next, "CompactionStarted", "native", nil); err != nil {
		return err
	}
	request := clone(r.prepared.Request)
	r.launch("native", r.agent.modelSlot, func(parent context.Context) taskResult {
		ctx, cancel := context.WithTimeout(parent, r.agent.limits.CompactionTimeout)
		defer cancel()
		native, err := client.CompactContext(ctx, request)
		return taskResult{response: Response{Compaction: &native}, err: err}
	})
	return nil
}
func (r *agentLoop) acceptNative(native *NativeCompaction) error {
	if native == nil {
		return r.finish(Failed, ErrModelResponse)
	}
	update, err := r.context.PrepareNativeUpdate(r.ctx, r.context.Snapshot(), r.prepared.Request, *native, r.binding, r.tools.definitions())
	if err != nil {
		return r.finish(Failed, err)
	}
	next := clone(r.state)
	next.Context = update.Next
	update.Record.ID = id.NewV7()
	next.Compactions = append(next.Compactions, update.Record)
	next.Turns[len(next.Turns)-1].Status = Preparing
	return r.commit(next, "CompactionApplied", "native", nil)
}
