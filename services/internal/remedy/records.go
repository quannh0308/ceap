package remedy

import "context"

// Gaps is one GAPS# record: where the error of one model comes from on one data version.
type Gaps struct {
	Ref          string   `json:"ref"`
	DataVersion  int      `json:"dataVersion"`
	Replay       string   `json:"replay"`
	RunID        string   `json:"runId"`
	At           string   `json:"at"`
	ModelVersion int      `json:"modelVersion"`
	Source       string   `json:"source"`
	Decider      string   `json:"decider,omitempty"`
	TestFrom     string   `json:"testFrom,omitempty"`
	TestEnd      string   `json:"testEnd,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	Examples     int      `json:"examples"`
	Positives    int      `json:"positives"`
	Slices       int      `json:"slices"`
	TooSmall     int      `json:"tooSmall"`
	Held         *int     `json:"held,omitempty"`
	Draws        int      `json:"draws"`
	Confirmed    []Slice  `json:"confirmed"`
	Features     []Impact `json:"features"`
}

type Slice struct {
	Feature        string   `json:"feature"`
	Value          string   `json:"value"`
	Examples       int      `json:"examples"`
	Positives      int      `json:"positives"`
	AUC            *float64 `json:"auc"`
	CalibrationGap float64  `json:"calibrationGap"`
	ExcessB        float64  `json:"excessB"`
	Low            float64  `json:"low"`
	High           float64  `json:"high"`
	ErrorShare     float64  `json:"errorShare"`
	RowShare       float64  `json:"rowShare"`
}

type Impact struct {
	Feature    string  `json:"feature"`
	PSI        float64 `json:"psi"`
	NullPSI    float64 `json:"nullPsi"`
	Importance float64 `json:"importance"`
	Impact     float64 `json:"impact"`
}

// Event is one rung run, gate result, proposal, cap or roll back of one model.
type Event struct {
	At          string  `json:"at"`
	Rung        int     `json:"rung"`
	Action      string  `json:"action"`
	Text        string  `json:"text"`
	Version     int     `json:"version,omitempty"`
	DataVersion int     `json:"dataVersion,omitempty"`
	CostUSD     float64 `json:"costUsd,omitempty"`
}

// Proposal is a passed gate that waits for a person, or a rung a cap stopped.
type Proposal struct {
	State      string  `json:"state"`
	Reason     string  `json:"reason"`
	Version    int     `json:"version"`
	Current    int     `json:"current"`
	AUC        float64 `json:"auc"`
	CurrentAUC float64 `json:"currentAuc"`
	GapLow     float64 `json:"gapLow"`
	GapHigh    float64 `json:"gapHigh"`
	Bar        bool    `json:"bar"`
}

// Override is what a passed rung 0, 1 or 2 changed for the champion, with its own version.
type Override struct {
	Version     int            `json:"version"`
	ForModel    int            `json:"forModel"`
	Decider     string         `json:"decider,omitempty"`
	Calibrator  map[string]any `json:"calibrator,omitempty"`
	TopCut      *float64       `json:"topCut,omitempty"`
	Rung        int            `json:"rung"`
	DataVersion int            `json:"dataVersion"`
	Previous    *Override      `json:"previous,omitempty"`
}

// Store keeps the remedy records of one model.
type Store interface {
	ReadGaps(ctx context.Context, ref string) (*Gaps, error)
	ReadMode(ctx context.Context, ref string) (string, error)
	PutMode(ctx context.Context, ref, mode string) error
	ListEvents(ctx context.Context, ref string) ([]Event, error)
	AddEvent(ctx context.Context, ref string, e Event) error
	ReadProposal(ctx context.Context, ref string, rung int) (*Proposal, error)
	PutProposal(ctx context.Context, ref string, rung int, p Proposal) error
	ReadPointer(ctx context.Context, ref string) (champion, previous int, err error)
	MovePointer(ctx context.Context, ref string, to, from int, reason string) error
	ReadOverride(ctx context.Context, ref string) (*Override, error)
	PutOverride(ctx context.Context, ref string, o Override) error
	MonthSpent(ctx context.Context, ref, month string) ([6]float64, error)
	AddSpent(ctx context.Context, ref, month string, rung int, usd float64) error
}
