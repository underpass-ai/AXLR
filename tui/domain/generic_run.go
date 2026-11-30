package domain

// GenericRun is what the generic loop keeps of a definition: each step's
// prompt and the terminal states.
type GenericRun struct {
	Prompts  map[string]string
	Terminal []string
	// Waiting is the state the ceremony waits in for something outside the
	// console (a human guard, a server-owned step): its last step is
	// handed back, so there is none to remind or cancel, and the next
	// axlr_step_done reads MADE again and applies the transition it then
	// enables. Empty while a step of the model's is open.
	Waiting string
}
