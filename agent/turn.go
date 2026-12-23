package agent

import "time"

type TurnStatus string

const (
	Preparing         TurnStatus = "preparing"
	Compacting        TurnStatus = "compacting"
	Generating        TurnStatus = "generating"
	ExecutingTools    TurnStatus = "executing_tools"
	WaitingApproval   TurnStatus = "waiting_approval"
	WaitingToolResult TurnStatus = "waiting_tool_result"
	Completed         TurnStatus = "completed"
	Failed            TurnStatus = "failed"
	Interrupted       TurnStatus = "interrupted"
)

type SessionPhase string

const (
	Idle                     SessionPhase = "idle"
	Active                   SessionPhase = "active"
	SessionWaitingApproval   SessionPhase = "waiting_approval"
	SessionWaitingToolResult SessionPhase = "waiting_tool_result"
)

type SessionStatus struct {
	Phase        SessionPhase
	ActiveTurnID string
	ApprovalID   string
}
type Turn struct {
	ID            string
	InputID       string
	InputDigest   string
	ModelID       string
	ModelRevision string
	Status        TurnStatus
	Started       time.Time
	Ended         *time.Time
	Prompt        *SystemPrompt
	Workspace     WorkspaceBinding
	Messages      []Message
	ModelCalls    []ModelCall
	Executions    []ToolExecution
	Failure       string
}
type ModelCall struct {
	ID            string
	Status        string
	ActualModel   string
	Tools         []ToolDefinition
	ToolVersions  map[string]string
	Input         Measurement
	Usage         *Usage
	FinishReason  FinishReason
	RequestDigest string
}
type ToolExecution struct {
	ID          string
	Call        ToolCall
	ToolVersion string
	ModelCallID string
	Status      string
	Approval    *Approval
	Output      *Output
	Expires     *time.Time
}
type Approval struct {
	ID             string
	Expires        time.Time
	Decision       *Decision
	PolicyRevision string
}
type ApprovalDecision struct {
	ID       string
	Decision Decision
}
type ToolReport struct {
	TurnID      string
	CallID      string
	ExecutionID string
	Output      Output
}

func (t Turn) terminal() bool {
	return t.Status == Completed || t.Status == Failed || t.Status == Interrupted
}
func (s Checkpoint) Status() SessionStatus {
	result := SessionStatus{Phase: Idle, ActiveTurnID: s.ActiveTurnID}
	for _, turn := range s.Turns {
		if turn.ID == s.ActiveTurnID {
			result.Phase = Active
			switch turn.Status {
			case WaitingApproval:
				result.Phase = SessionWaitingApproval
				for _, execution := range turn.Executions {
					if execution.Approval != nil && execution.Approval.Decision == nil {
						result.ApprovalID = execution.Approval.ID
					}
				}
			case WaitingToolResult:
				result.Phase = SessionWaitingToolResult
			}
		}
	}
	return result
}
