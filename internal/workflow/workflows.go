package workflow

import "time"

type Settings struct {
	MaxImplementing int
	Model           string
	// NotPlannedPollInterval is how often an implement workflow reads whether
	// its issue was closed as not planned.
	NotPlannedPollInterval time.Duration
}

type Workflows struct {
	Settings Settings
}
