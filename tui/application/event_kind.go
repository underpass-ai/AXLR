package application

type EventKind string

const (
	EventSession              EventKind = "session"
	EventProviderActivity     EventKind = "provider_activity"
	EventToolCallProgress     EventKind = "tool_call_progress"
	EventReasoningProgress    EventKind = "reasoning_progress"
	EventToolExecutionStarted EventKind = "tool_execution_started"
	EventTextDelta            EventKind = "text_delta"
	EventStreamStart          EventKind = "stream_start"
	EventState                EventKind = "state"
	EventToolActivity         EventKind = "tool_activity"
	EventUsage                EventKind = "usage"
	EventContextCompacted     EventKind = "context_compacted"
	// EventModelRouted: the execution's routing sent a request to Model,
	// or a request that failed in passing went to the same Model again.
	EventModelRouted EventKind = "model_routed"
	// EventFinalCheck: Jev's final check of an answer that was due ended
	// as FinalCheck says, skipped included.
	EventFinalCheck EventKind = "final_check"
)
