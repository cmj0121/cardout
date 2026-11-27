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
	Kind  string `json:"kind"` // created | reorder | comment | close | status | edit
	Text  string `json:"text"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

type Pick struct {
	At    string `json:"at"`
	Agent string `json:"agent"`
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
)
