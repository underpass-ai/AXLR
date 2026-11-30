package domain

// SettledMemory is the ref of a memory the console settled for the turn
// whose person's prompt is at PromptIndex of the transcript.
type SettledMemory struct {
	PromptIndex int
	Ref         string
}

// MaxSettledMemories bounds SessionInstance.Settled.
const MaxSettledMemories = 64
