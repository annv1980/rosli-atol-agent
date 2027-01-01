package agent

// The live child's observation is not part of the journaled fiscal result.
type printProgress struct {
	ID    string `json:"id"`
	FD    int    `json:"fd"`
	Stage string `json:"stage"`
}

func (w *originalPrint) progress() *printProgress {
	if w == nil || w.stage == "" || w.observedIdle || w.proof.Kind != "sell" {
		return nil
	}
	return &printProgress{ID: w.intent.ID, FD: w.proof.Position.FD, Stage: w.stage}
}

// The paper sensor can already be positive while the printer is busy.
// Such a reading permits observation only, never a continuation or a proof.
func (w *originalPrint) observeProgress(state printerState, complete bool) {
	if !w.active(state) || state.marker(w.intent, w.proof) != w.marker {
		return
	}
	switch {
	case complete && !state.Paper:
		w.stage = "paper_out"
	case state.Paper && w.continued:
		w.stage = "continuing"
	case state.Paper && !w.attempted:
		w.stage = "checking"
	}
}
