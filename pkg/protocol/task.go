package protocol

import "encoding/json"

const (
	TypeTaskExecute        = "task.execute"
	TypeTaskExecuteAck     = "task.execute_ack"
	TypeTaskStarted        = "task.started"
	TypeTaskProgress       = "task.progress"
	TypeTaskLog            = "task.log"
	TypeTaskCheckpoint     = "task.checkpoint"
	TypeTaskCompleted      = "task.completed"
	TypeTaskFailed         = "task.failed"
	TypeTaskResultAck      = "task.result_ack"
	TypeTaskCancel         = "task.cancel"
	TypeTaskCancelAck      = "task.cancel_ack"
	TypeTaskCancelled      = "task.cancelled"
	TypeTaskSyncRunning    = "task.sync_running"
	TypeTaskSyncRunningAck = "task.sync_running_ack"
)

// TaskExecute 中心 → Executor（1.1 用 job_code）。
type TaskExecute struct {
	ExecutionID    string          `json:"execution_id"`
	AttemptID      string          `json:"attempt_id"`
	AttemptNumber  int             `json:"attempt_number"`
	LeaseToken     string          `json:"lease_token"`
	LeaseExpiresAt string          `json:"lease_expires_at"`
	JobCode        string          `json:"job_code"`
	JobName        string          `json:"job_name,omitempty"`
	Params         json.RawMessage `json:"params"`
	State          json.RawMessage `json:"state"`
	StateVersion   uint64          `json:"state_version"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
	DeadlineAt     string          `json:"deadline_at,omitempty"`
	TriggerType    string          `json:"trigger_type,omitempty"`
	HandlerVersion string          `json:"handler_version,omitempty"`
}

type TaskExecuteAck struct {
	AttemptID  string     `json:"attempt_id"`
	LeaseToken string     `json:"lease_token"`
	Accepted   bool       `json:"accepted"`
	Error      *ErrorBody `json:"error,omitempty"`
}

type TaskStarted struct {
	AttemptID  string `json:"attempt_id"`
	LeaseToken string `json:"lease_token"`
	StartedAt  string `json:"started_at"`
}

type TaskProgress struct {
	AttemptID  string   `json:"attempt_id"`
	LeaseToken string   `json:"lease_token"`
	Percent    *float64 `json:"percent,omitempty"`
	Message    string   `json:"message,omitempty"`
}

type TaskLogEntry struct {
	Seq     int64           `json:"seq"`
	Level   string          `json:"level"`
	Message string          `json:"message"`
	Stream  string          `json:"stream,omitempty"`
	Fields  json.RawMessage `json:"fields,omitempty"`
	Ts      string          `json:"ts"`
}

type TaskLog struct {
	AttemptID    string         `json:"attempt_id"`
	LeaseToken   string         `json:"lease_token"`
	Entries      []TaskLogEntry `json:"entries"`
	Dropped      int            `json:"dropped,omitempty"`
	DroppedInfo  int            `json:"dropped_info,omitempty"`
	DroppedWarn  int            `json:"dropped_warn,omitempty"`
	DroppedError int            `json:"dropped_error,omitempty"`
}

type TaskCheckpoint struct {
	AttemptID  string          `json:"attempt_id"`
	LeaseToken string          `json:"lease_token"`
	State      json.RawMessage `json:"state"`
}

type TaskCompleted struct {
	AttemptID  string          `json:"attempt_id"`
	LeaseToken string          `json:"lease_token"`
	FinishedAt string          `json:"finished_at"`
	Result     json.RawMessage `json:"result,omitempty"`
	NextState  json.RawMessage `json:"next_state,omitempty"`
}

type TaskFailedError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

type TaskFailed struct {
	AttemptID  string          `json:"attempt_id"`
	LeaseToken string          `json:"lease_token"`
	FinishedAt string          `json:"finished_at"`
	Reason     string          `json:"reason"`
	Error      TaskFailedError `json:"error"`
	ExitCode   *int            `json:"exit_code,omitempty"`
}

type TaskResultAck struct {
	Status          string `json:"status"` // OK|REJECTED|RETRY_LATER
	AttemptID       string `json:"attempt_id"`
	Code            string `json:"code,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	Message         string `json:"message,omitempty"`
	AckedThroughSeq *int64 `json:"acked_through_seq,omitempty"`
}

// TaskCancel 中心 → Executor。
type TaskCancel struct {
	ExecutionID  string `json:"execution_id,omitempty"`
	AttemptID    string `json:"attempt_id"`
	LeaseToken   string `json:"lease_token,omitempty"`
	Reason       string `json:"reason,omitempty"`
	GraceSeconds int    `json:"grace_seconds,omitempty"`
}

type TaskCancelAck struct {
	AttemptID  string `json:"attempt_id"`
	LeaseToken string `json:"lease_token,omitempty"`
	State      string `json:"state"` // CANCELLING|NOT_FOUND|…
}

type TaskCancelled struct {
	AttemptID  string `json:"attempt_id"`
	LeaseToken string `json:"lease_token"`
	FinishedAt string `json:"finished_at"`
	StoppedBy  string `json:"stopped_by,omitempty"`
}

// TaskSyncRunning 重连后上报本机仍在跑的 attempts（E→C）。
type TaskSyncRunning struct {
	Attempts []TaskSyncRunningItem `json:"attempts"`
}

type TaskSyncRunningItem struct {
	ExecutionID string `json:"execution_id"`
	AttemptID   string `json:"attempt_id"`
	LeaseToken  string `json:"lease_token"`
}

type TaskSyncRunningAck struct {
	Results []TaskSyncRunningResult `json:"results"`
}

type TaskSyncRunningResult struct {
	AttemptID      string `json:"attempt_id"`
	Status         string `json:"status"` // OK|GONE|REJECTED
	LeaseExpiresAt string `json:"lease_expires_at,omitempty"`
	Message        string `json:"message,omitempty"`
}
