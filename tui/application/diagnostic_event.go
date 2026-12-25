package application

// DiagnosticEvent carries numeric measurements and allowlisted labels only.
// In particular, never add raw text, errors, model IDs, paths, or tool names.
// The execution's correlation ids are the one exception: validated safe
// ASCII the control plane chose, so a trace can be joined to its task.
type DiagnosticEvent struct {
	// Correlation is the execution's ids (docs/runtime-contract.md), set on
	// every record of an execution that has them.
	Correlation      *DiagnosticCorrelation `json:"correlation,omitempty"`
	OriginalMessages int                    `json:"original_messages,omitempty"`
	DroppedMessages  int                    `json:"dropped_messages,omitempty"`
	OriginalBytes    int                    `json:"original_bytes,omitempty"`
	ProjectedBytes   int                    `json:"projected_bytes,omitempty"`
	ContextCutIndex  int                    `json:"context_cut_index,omitempty"`
	// PromptBudgetTokens is the cap of the request's whole context and
	// ReservedTokens what a local model's window keeps beyond it for the
	// reply and the tokenizer margin.
	PromptBudgetTokens  int                `json:"prompt_budget_tokens,omitempty"`
	ReservedTokens      int                `json:"reserved_tokens,omitempty"`
	MessageBytes        int                `json:"message_bytes,omitempty"`
	ToolSchemaBytes     int                `json:"tool_schema_bytes,omitempty"`
	Endpoint            DiagnosticEndpoint `json:"endpoint,omitempty"`
	ToolOrdinal         int                `json:"tool_ordinal,omitempty"`
	PluginOrdinal       int                `json:"plugin_ordinal,omitempty"`
	Action              DiagnosticAction   `json:"action,omitempty"`
	SpanID              uint64             `json:"span_id,omitempty"`
	ParentSpanID        uint64             `json:"parent_span_id,omitempty"`
	ElapsedMicroseconds int64              `json:"elapsed_us,omitempty"`
	RequestID           uint64             `json:"request_id,omitempty"`
	Messages            int                `json:"messages,omitempty"`
	Tools               int                `json:"tools,omitempty"`
	HTTPStatus          int                `json:"http_status,omitempty"`
	Stage               DiagnosticStage    `json:"stage"`
	OperationID         uint64             `json:"operation_id,omitempty"`
	Chunks              int                `json:"chunks,omitempty"`
	Bytes               int                `json:"bytes,omitempty"`
	ElapsedMilliseconds int64              `json:"elapsed_ms,omitempty"`
	// Token usage the provider reported for a request, with the prompt
	// tokens it read from and wrote to its prompt cache, the completion
	// tokens spent reasoning and the cost in dollars when reported.
	PromptTokens     int                  `json:"prompt_tokens,omitempty"`
	CompletionTokens int                  `json:"completion_tokens,omitempty"`
	CachedTokens     int                  `json:"cached_tokens,omitempty"`
	CacheWriteTokens int                  `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int                  `json:"reasoning_tokens,omitempty"`
	CostUSD          float64              `json:"cost_usd,omitempty"`
	Width            int                  `json:"width,omitempty"`
	Height           int                  `json:"height,omitempty"`
	ErrorClass       DiagnosticErrorClass `json:"error_class,omitempty"`
}
