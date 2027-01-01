package models

import "time"

// Stage names used in a document's processing trace.
const (
	StepParse     = "parse"
	StepCopy      = "copy"
	StepQuestions = "questions"
	StepEmbed     = "embed"
	StepSummarize = "summarize"
	StepExtract   = "extract" // Graph: read things and connections
	StepConnect   = "connect" // Graph: match them to what is known and save
	StepFinalize  = "finalize"
)

// Outcomes of one stage run.
const (
	StepOK      = "ok"
	StepFailed  = "failed"
	StepStopped = "stopped" // shutdown, deleted, restarted or taken over
	StepSkipped = "skipped"
	StepPaused  = "paused" // the cost guard paused the document before this step
)

// IngestStep is one run of one processing stage; a trace lists them in order.
type IngestStep struct {
	Stage      string    `json:"stage"`
	Attempt    int       `json:"attempt"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	// ModelCalls are the chat model calls the step made.
	ModelCalls int64 `json:"model_calls,omitempty"`
	// Detail holds stage-specific facts (parser, pages, chunks, calls, skip reason).
	Detail map[string]any `json:"detail,omitempty"`
}

// MaxIngestSteps caps a trace; the oldest steps are dropped past it.
const MaxIngestSteps = 60
