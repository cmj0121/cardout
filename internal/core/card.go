// The card and the shapes that file, edit, list and move it.

package core

// Card is one unit of work on the board: an epic, story, task or bug.
type Card struct {
	Key       string   `json:"key"`
	ShortKey  string   `json:"shortKey"` // CO-<ID>, the key without its repo hash; unique only within the repo
	Repo      string   `json:"repo"`
	ID        int      `json:"id"`
	Type      string   `json:"type"`
	Status    string   `json:"status"`
	Subject   string   `json:"subject"`
	Summary   string   `json:"summary"`
	AC        []string `json:"ac"`     // never nil: [] when empty
	Parent    *string  `json:"parent"` // null when none
	Rank      int64    `json:"rank"`   // an opaque sort key: unique in its repository, sparse, may be negative
	Pick      *Pick    `json:"pick"`
	Branch    *string  `json:"branch"`
	PR        *string  `json:"pr"`
	Agent     *string  `json:"agent"`           // agent name prefix that may pick it; null = any agent
	Model     *string  `json:"model"`           // model the working sub-agent should use; null = the coordinator's choice
	Steps     *Steps   `json:"steps,omitempty"` // its own agent, model and skills per step; nil when it sets none
	Step      *Step    `json:"step"`            // the step it is in, derived; null when in none
	Issue     *Issue   `json:"issue"`           // the GitHub issue it is linked to; null = none
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	// Activity is the card's log, ordered by insertion (seq), on a read or write of one card: never
	// nil there. A list or tree does not load it: nil, and no key in JSON.
	Activity []Event `json:"activity,omitzero"`
	// LastQueue is the card's latest queue event, kept when it is unqueued; nil when never queued.
	LastQueue *EventRef `json:"lastQueue,omitempty"`
	// LastBlock is the latest event that moved the card into blocked, with its text; nil unless blocked.
	LastBlock *EventRef `json:"lastBlock,omitempty"`
	// IssuePending is set while the card waits for its GitHub issue to be created; Issue is null then.
	IssuePending *IssuePending `json:"issuePending,omitempty"`

	PassedAt       *string  `json:"passedAt"` // null until card_pass
	VerifyFailures int      `json:"verifyFailures"`
	ReviewRounds   int      `json:"reviewRounds"` // "Request changes" handbacks since it last left blocked
	Routine        bool     `json:"routine"`      // a task that starts over from initial each time a round of it ends
	Round          int      `json:"round"`        // rounds of a routine task finished so far
	MergeChecks    int      `json:"mergeChecks"`
	MergeDueAt     *string  `json:"mergeDueAt"` // null unless passed
	VerifyBase     *string  `json:"verifyBase"` // default-branch head when the card last entered verifying; null when unknown
	StackedOn      *string  `json:"stackedOn"`  // the card whose branch this one is stacked on; null when none
	BlockCause     *string  `json:"blockCause"` // why the card is blocked (Block*); null unless blocked
	DependsOn      []string `json:"dependsOn"`  // the cards this one waits on before it is dispatched; never nil
	// WaitingOn are the DependsOn of an initial or queued card that have neither passed nor merged;
	// derived, never nil, and empty once the card has started.
	WaitingOn []string `json:"waitingOn"`
	// ClosedDeps are the WaitingOn that were closed having neither passed nor merged: they never
	// pass, so the card waits until a human changes its dependencies. One closed after it passed
	// or merged counts as done.
	// Derived, never nil.
	ClosedDeps []string `json:"closedDeps"`
	Derived    bool     `json:"derived"` // true for epic/story status (D4); false for an empty goal
	// HierarchyViolation says why the card sits beneath a parent the hierarchy does not allow, a
	// placement filed before the rule was enforced; derived, null when it sits where it may.
	HierarchyViolation *string `json:"hierarchyViolation"`

	// PickToken is the holder's token, set only on the card PickCard returns; only its hash is stored.
	PickToken string `json:"-"`
	// HandedOver is set only on the card a holder's move returns: the move ended the holder's pick,
	// as the card's new step is for another agent or model. Never stored.
	HandedOver bool `json:"handedOver,omitempty"`
}

// Pick is an agent's hold on a card, kept alive by its lease.
type Pick struct {
	At         string  `json:"at"` // when picked
	Agent      string  `json:"agent"`
	Model      *string `json:"model"`      // the model the holder reported at its pick, else nil
	LeaseUntil string  `json:"leaseUntil"` // last holder action + handle time
}

// Node is a card with the cards beneath it.
type Node struct {
	Card     Card   `json:"card"`
	Children []Node `json:"children"` // never nil
}

// Closed is a closed card with the keys, in rank order, of the open cards its close blocked
// because they were stacked on it, and of the passed ones whose merge checks a landed close
// started over; never nil.
type Closed struct {
	Card
	StackedBlocked   []string `json:"stackedBlocked"`
	StackedRestarted []string `json:"stackedRestarted"`
}

// CardFilter selects cards of one repo; an empty slice means no filter.
type CardFilter struct {
	Repo         string
	Status, Type []string
	Query        string // trimmed; "" = no filter; case-insensitive substring of subject or summary
	// Touched, when not empty, keeps only the cards these keys name and the cards whose listed
	// values follow from them (see Touched); a key that names no card of the repo is ignored.
	Touched []string
	Parent  string // "" = no filter; else only the direct children of this card key
	// Approved answers NotApproved instead of the cards of a repository whose review is pending or
	// rejected, for a caller that offers them as work.
	Approved bool
}

// CardPage is one page of a card list in rank order; Next continues it after the last card,
// "" when it is the last page.
type CardPage struct {
	Cards []Card
	Next  string
}

// NewCard is a card to file.
type NewCard struct {
	Repo, Type, Subject, Summary string
	AC                           []string
	Parent                       *string
	Agent, Model                 *string  // nil or blank = none
	Steps                        *Steps   // its own agent, model and skills per step; nil = none
	DependsOn                    []string // keys of the cards it waits on; a task or bug only
	Routine                      bool     // a routine task; a task only
	Place                        string   // "top" | "bottom"; "" -> "bottom"
	Issue                        *Issue   // set only by ImportIssues
	WantIssue                    bool     // to get a GitHub issue; the store sets it from the repository's rules
}

// CardPatch edits a card; a nil field is unchanged.
type CardPatch struct {
	Subject, Summary, Type *string
	AC                     *[]string
	SetParent              bool // true -> Parent applies (nil clears the parent)
	Parent                 *string
	SetBranch              bool // true -> Branch applies (nil clears the branch)
	Branch                 *string
	SetPR                  bool // true -> PR applies (nil clears the pull request)
	PR                     *string
	SetAgent               bool // true -> Agent applies (nil or blank clears it)
	Agent                  *string
	SetModel               bool // true -> Model applies (nil or blank clears it)
	Model                  *string
	SetSteps               bool // true -> Steps replaces all of the card's steps (nil clears them)
	Steps                  *Steps
	SetStackedOn           bool // true -> StackedOn applies (nil or blank clears it)
	StackedOn              *string
	DependsOn              *[]string // non-nil -> replaces the dependencies (empty clears them)
	Routine                *bool     // non-nil -> sets whether it is a routine task (a task only)
}

// Target is a move anchor; exactly one field is non-empty.
type Target struct{ Before, After string }

// Moved is a move's result: the repository's cards in the new rank order, and whether placing
// the card rewrote the rank of every card of the repository instead of the moved card's alone.
type Moved struct {
	Cards    []Card
	Respaced bool
}
