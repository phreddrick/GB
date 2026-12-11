package engine

type CompletionChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type CompletionShip struct {
	CompletionChoice
	Type  string   `json:"type"`
	Roles []string `json:"roles"`
}

// BrowserCompletion contains only bounded, displayable tokens. It never
// receives the draft command or exposes the raw world records.
type BrowserCompletion struct {
	Topics     []CompletionChoice  `json:"topics"`
	Player     int                 `json:"player"`
	Path       string              `json:"path"`
	Prefixes   map[string]string   `json:"prefixes"`
	BuildTypes []CompletionChoice  `json:"build_types"`
	Scope      string              `json:"scope"`
	Commands   map[string][]string `json:"commands"`
	Places     []CompletionChoice  `json:"places"`
	Stars      []CompletionChoice  `json:"stars"`
	Races      []CompletionChoice  `json:"races"`
	Ships      []CompletionShip    `json:"ships"`
	Types      []CompletionChoice  `json:"types"`
	Factory    bool                `json:"factory"`
	Guest      bool                `json:"guest"`
	Truncated  bool                `json:"truncated"`
}
