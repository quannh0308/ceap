package writeup

// Brief is CEAP's brief of a family in the API's WrittenBrief shape; the REST layer copies it field by field.
type Brief struct {
	ID        string       `json:"id"`
	Main      MainRef      `json:"main"`
	State     string       `json:"state"`
	WrittenAt string       `json:"writtenAt"`
	Stale     bool         `json:"stale"`
	Reading   *bool        `json:"reading,omitempty"`
	Version   string       `json:"version,omitempty"`
	Analysed  Analysed     `json:"analysed"`
	Learnt    []Item       `json:"learnt"`
	Built     BuiltPart    `json:"built"`
	Runs      RunsPart     `json:"runs"`
	Cost      CostPart     `json:"cost"`
	Suggests  []Suggestion `json:"suggests"`
	Note      string       `json:"suggestsNote,omitempty"`
}

// MainRef names the main table and its version.
type MainRef struct {
	Table   string `json:"table"`
	Version int    `json:"version"`
}

// Analysed is the opening section with the domain line.
type Analysed struct {
	Text    string       `json:"text"`
	Domain  DomainLine   `json:"domain"`
	Honesty string       `json:"honesty,omitempty"`
	Fold    string       `json:"fold,omitempty"`
	Tables  []TableCount `json:"tables,omitempty"`
}

// DomainLine is the domain as the Analysed line says it.
type DomainLine struct {
	ID         string   `json:"id"`
	State      string   `json:"state"`
	Title      string   `json:"title,omitempty"`
	Place      string   `json:"place,omitempty"`
	From       []string `json:"from,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Changeable bool     `json:"changeable"`
}

// TableCount is one other table of the family by noun.
type TableCount struct {
	Noun string `json:"noun"`
	Rows int64  `json:"rows"`
}

// Item is one Learnt item.
type Item struct {
	Text     string         `json:"text"`
	Strength string         `json:"strength"`
	ReadAs   string         `json:"readAs,omitempty"`
	Link     string         `json:"link,omitempty"`
	Source   *SourceRef     `json:"source,omitempty"`
	Practice *PracticeState `json:"practice,omitempty"`
}

// SourceRef is a playbook source as the brief links it.
type SourceRef struct {
	URL   string `json:"url"`
	Read  string `json:"read"`
	Title string `json:"title,omitempty"`
	Quote string `json:"quote,omitempty"`
}

// Suggestion is one Suggests action.
type Suggestion struct {
	Text     string         `json:"text"`
	ActionID string         `json:"actionId"`
	Kind     string         `json:"kind"`
	Who      string         `json:"who"`
	Mode     string         `json:"mode,omitempty"`
	State    *PracticeState `json:"state,omitempty"`
	Source   *SourceRef     `json:"source,omitempty"`
}

// BuiltPart is the Built sentence with its items.
type BuiltPart struct {
	Text   string      `json:"text"`
	Fold   string      `json:"fold,omitempty"`
	ReadAt string      `json:"readAt,omitempty"`
	Items  []BuiltLine `json:"items"`
}

// BuiltLine is one built item as the fold lists it.
type BuiltLine struct {
	Purpose  string `json:"purpose"`
	Store    string `json:"store"`
	Size     string `json:"size,omitempty"`
	Count    *int64 `json:"count,omitempty"`
	Engineer string `json:"engineer,omitempty"`
}

// RunsPart is the Runs on its own sentence with its flows.
type RunsPart struct {
	Text   string    `json:"text"`
	Fold   string    `json:"fold,omitempty"`
	ReadAt string    `json:"readAt,omitempty"`
	Items  []RunLine `json:"items"`
}

// RunLine is one flow as the fold lists it.
type RunLine struct {
	Trigger   string   `json:"trigger"`
	Services  []string `json:"services"`
	Title     string   `json:"title,omitempty"`
	Last      string   `json:"last,omitempty"`
	Next      string   `json:"next,omitempty"`
	PerRunUSD *float64 `json:"perRunUsd,omitempty"`
}

// CostPart is the Cost sentence with its split.
type CostPart struct {
	Text        string             `json:"text"`
	Fold        string             `json:"fold,omitempty"`
	QuietDayUSD *float64           `json:"quietDayUsd,omitempty"`
	Avg14USD    *float64           `json:"avg14Usd,omitempty"`
	ByService   map[string]float64 `json:"byService,omitempty"`
	Accuracy    map[string]string  `json:"accuracy,omitempty"`
	NotCounted  []string           `json:"notCounted"`
	Source      string             `json:"source"`
}
