// Package store holds the cardout domain model and its persistence.
package store

import (
	"context"
	"errors"
)

type Actor struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type Event struct {
	At    string `json:"at"`
	Actor Actor  `json:"actor"`
	Kind  string `json:"kind"` // created | reorder | comment | close | status | edit | pick | release | renew | fail | pass | block | merge | rules | link
	Text  string `json:"text"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

type Pick struct {
	At         string `json:"at"` // when picked
	Agent      string `json:"agent"`
	LeaseUntil string `json:"leaseUntil"` // last holder action + handle time
}

type Repo struct {
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	NextID int    `json:"nextId"`
}

type Card struct {
	Key       string   `json:"key"`
	Repo      string   `json:"repo"`
	ID        int      `json:"id"`
	Type      string   `json:"type"`
	Status    string   `json:"status"`
	Subject   string   `json:"subject"`
	Summary   string   `json:"summary"`
	AC        []string `json:"ac"`     // never nil: [] when empty
	Parent    *string  `json:"parent"` // null when none
	Rank      int      `json:"rank"`
	Pick      *Pick    `json:"pick"`
	Branch    *string  `json:"branch"`
	PR        *string  `json:"pr"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	Activity  []Event  `json:"activity"` // never nil; ordered by insertion (seq)

	PassedAt       *string `json:"passedAt"` // null until card_pass
	VerifyFailures int     `json:"verifyFailures"`
	MergeChecks    int     `json:"mergeChecks"`
	MergeDueAt     *string `json:"mergeDueAt"` // null unless passed
	Derived        bool    `json:"derived"`    // true for epic/story status (D4)
}

type NewTree struct {
	Type, Subject, Summary string
	AC                     []string
	Children               []NewTree
}

type MergeResult struct {
	Merged  []string `json:"merged"`  // landed → merged
	Counted []string `json:"counted"` // not landed, count+1, next due set
	Blocked []string `json:"blocked"` // count reached the limit
	Skipped []string `json:"skipped"` // closed, blocked, merged, unknown, not due, epic/story
}

type Node struct {
	Card     Card   `json:"card"`
	Children []Node `json:"children"` // never nil
}

var Statuses = []string{"initial", "planning", "processing", "verifying", "merged", "closed", "blocked"}
var Types = []string{"epic", "story", "task", "bug"}

// CardFilter selects cards of one repo; an empty slice means no filter.
type CardFilter struct {
	Repo         string
	Status, Type []string
}

// NewRepo creates a repo; an empty Hash is generated.
type NewRepo struct{ Hash, Name string }

type NewCard struct {
	Repo, Type, Subject, Summary string
	AC                           []string
	Parent                       *string
	Place                        string // "top" | "bottom"; "" -> "bottom"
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
}

// Target is a move anchor; exactly one field is non-empty.
type Target struct{ Before, After string }

type Code string

const (
	Invalid   Code = "invalid"
	NotFound  Code = "not_found"
	CrossRepo Code = "cross_repo"
	Forbidden Code = "forbidden"
	Conflict  Code = "conflict"
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return e.Message }

// CodeOf returns the store code of err, or "" when err is not a *Error.
func CodeOf(err error) Code {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}

type Store interface {
	ListRepos(ctx context.Context) ([]Repo, error)
	PublicRepos(ctx context.Context) ([]Repo, error)           // seo.visibility public, ListRepos order; one query
	PublicRepo(ctx context.Context, hash string) (Repo, error) // NotFound unless it exists and is public
	CreateRepo(ctx context.Context, in NewRepo) (Repo, error)
	ListCards(ctx context.Context, f CardFilter) ([]Card, error)
	Counts(ctx context.Context, repo string) (map[string]int, error)
	GetCard(ctx context.Context, key string) (Card, error)
	Ancestors(ctx context.Context, key string) ([]Card, error)
	Tree(ctx context.Context, key string) (Node, error)
	CreateCard(ctx context.Context, in NewCard, by Actor) (Card, error)
	UpdateCard(ctx context.Context, key string, p CardPatch, by Actor) (Card, error)
	MoveCard(ctx context.Context, key string, t Target, by Actor) ([]Card, error)
	Comment(ctx context.Context, key, text string, by Actor) (Card, error)
	CloseCard(ctx context.Context, key, text string, by Actor) (Card, error)
	Unblock(ctx context.Context, key, to, text string, by Actor) (Card, error)
	GetRules(ctx context.Context, repo string) (Rules, error)
	SyncRules(ctx context.Context, text []byte, by Actor) (Repo, Rules, error)                         // parses (D6)
	CreateTree(ctx context.Context, repo string, parent *string, root NewTree, by Actor) (Node, error) // one tx, appended at bottom in depth-first order
	PickCard(ctx context.Context, key string, by Actor) (Card, error)
	ReleaseCard(ctx context.Context, key, text string, by Actor) (Card, error)
	RenewCard(ctx context.Context, key string, by Actor) (Card, error)
	SetStatus(ctx context.Context, key, to, text string, by Actor) (Card, error) // holder status move
	FailVerify(ctx context.Context, key, text string, by Actor) (Card, error)
	PassCard(ctx context.Context, key, text string, by Actor) (Card, error)
	BlockCard(ctx context.Context, key, text string, by Actor) (Card, error)
	LinkCard(ctx context.Context, key string, branch, pr *string, by Actor) (Card, error) // nil = unchanged; at least one set
	MergeDue(ctx context.Context, repo string) (due []Card, open []string, err error)
	MergeReport(ctx context.Context, repo string, landed, checked []string, by Actor) (MergeResult, error)
	Close() error
}

// Text limits, in runes after trimming surrounding whitespace.
const (
	MaxRepoName  = 200
	MaxSubject   = 200
	MaxSummary   = 20000
	MaxACItems   = 100
	MaxACItem    = 1000
	MaxEventText = 20000 // comment, close and unblock reasons
	MaxAgentName = 100   // empty -> Invalid
	MaxBranch    = 200
	MaxPR        = 2000
)

// CreateTree limits: cards per tree and levels, the root being level 1.
const (
	MaxTreeNodes = 200
	MaxTreeDepth = 4
)
