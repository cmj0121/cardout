// The board file: the format a board is exported to and imported from, and how it is read and written.

package core

import (
	"bytes"
	"encoding/json"
	"io"
)

const (
	// BoardFormat is the format field of an exported board file.
	BoardFormat = "cardout-board"
	// BoardVersion is the file version this binary writes: version 4 added each repository's
	// review state. It also reads the versions from LegacyBoardVersion on, which carry none.
	BoardVersion = 4
	// workspaceBoardVersion is the first file version that names each repository's workspace.
	workspaceBoardVersion = 3
	// reviewBoardVersion is the first file version that carries each repository's review state.
	reviewBoardVersion = 4
	// LegacyBoardVersion is a file from before goal verification: an epic or story whose children
	// had all ended with one merged was merged, and its import keeps it merged .
	LegacyBoardVersion = 1

	// OnConflictRefuse leaves the database unchanged when a repository is already there.
	OnConflictRefuse = "refuse"
	// OnConflictReplace deletes each repository whose hash is already present, then imports it.
	// A URL that belongs to a different hash is still refused.
	OnConflictReplace = "replace"

	maxBoardBytes = 64 << 20
)

// TimeLayout is how every timestamp is stored and written: UTC with milliseconds.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// BoardFile is one board, without tokens, sessions or other secrets.
type BoardFile struct {
	Format       string      `json:"format"`
	Version      int         `json:"version"`
	ExportedAt   string      `json:"exportedAt"`
	Repositories []BoardRepo `json:"repositories"`
}

// BoardRepo is one repository and the cards on it. Rules is null when none were stored.
type BoardRepo struct {
	Hash          string      `json:"hash"`
	Workspace     string      `json:"workspace,omitempty"` // the owning workspace's slug; empty = default
	Name          string      `json:"name"`
	NextID        int         `json:"nextId"`
	URL           *string     `json:"url"`
	DefaultBranch *string     `json:"defaultBranch"`
	ReadStatus    string      `json:"readStatus"`
	LastReadError *string     `json:"lastReadError"`
	LastReadAt    *string     `json:"lastReadAt"`
	RulesHash     *string     `json:"rulesHash"`
	CursorSHA     string      `json:"cursorSha,omitempty"`
	CursorAt      *string     `json:"cursorAt"`
	LastCheckAt   *string     `json:"lastCheckAt"`
	Rules         *Rules      `json:"rules"`
	RulesSyncedAt string      `json:"rulesSyncedAt,omitempty"`
	RulesSyncedBy string      `json:"rulesSyncedBy,omitempty"`
	RulesSource   string      `json:"rulesSource,omitempty"` // SourceRemote | SourceAgent; empty = remote
	Review        string      `json:"review,omitempty"`      // ReviewPending | ReviewApproved | ReviewRejected; empty = approved
	Cards         []BoardCard `json:"cards"`
}

// BoardPick is a card's holder. LeaseAt is the stored lease, not the computed end.
type BoardPick struct {
	At      string `json:"at"`
	Agent   string `json:"agent"`
	LeaseAt string `json:"leaseAt"`
}

// BoardCard is a card as stored, including its activity in insertion order.
// Status is the stored status: an epic's derived status is not written here.
type BoardCard struct {
	Key            string     `json:"key"`
	ID             int        `json:"id"`
	Type           string     `json:"type"`
	Status         string     `json:"status"`
	Subject        string     `json:"subject"`
	Summary        string     `json:"summary"`
	AC             []string   `json:"ac"`
	Parent         *string    `json:"parent"`
	Rank           int64      `json:"rank"`
	Pick           *BoardPick `json:"pick,omitempty"`
	Branch         *string    `json:"branch"`
	PR             *string    `json:"pr"`
	CreatedAt      string     `json:"createdAt"`
	UpdatedAt      string     `json:"updatedAt"`
	PassedAt       *string    `json:"passedAt"`
	VerifyFailures int        `json:"verifyFailures"`
	ReviewRounds   int        `json:"reviewRounds,omitempty"`
	Routine        bool       `json:"routine,omitempty"`
	Round          int        `json:"round,omitempty"`
	MergeChecks    int        `json:"mergeChecks"`
	MergeDueAt     *string    `json:"mergeDueAt"`
	VerifyBase     *string    `json:"verifyBase"`
	StackedOn      *string    `json:"stackedOn,omitempty"`
	DependsOn      []string   `json:"dependsOn,omitempty"`
	Agent          *string    `json:"agent,omitempty"`
	Model          *string    `json:"model,omitempty"`
	Steps          *Steps     `json:"steps,omitempty"`
	Issue          *Issue     `json:"issue,omitempty"`
	BlockCause     *string    `json:"blockCause"` // null unless blocked; a file without it gives a blocked card BlockUnknown
	Activity       []Event    `json:"activity"`
}

// WorkspaceImport is how ImportWorkspace treats a file.
type WorkspaceImport struct {
	OnConflict string // OnConflictRefuse (the default when empty) or OnConflictReplace
	Confirm    string // the workspace's slug; OnConflictReplace is refused without it
	DryRun     bool   // answer the preview and write nothing
	// Pending starts each repository with a URL that the import adds as ReviewPending, requested by
	// the context's audit actor, and each one it replaces to which the import gives another URL.
	Pending bool
}

// ImportedRepo is one repository of an import: the cards the file holds for it and, when it
// replaces one already there, the cards that one holds now. Review is its state once imported, and
// ReviewRequested is true when the import itself makes it wait, not when it only leaves it waiting.
type ImportedRepo struct {
	Hash            string  `json:"hash"`
	Name            string  `json:"name"`
	URL             *string `json:"url"`
	Cards           int     `json:"cards"`
	CurrentCards    int     `json:"currentCards"`
	Review          string  `json:"review"`
	ReviewRequested bool    `json:"-"`
}

// ImportPreview is what an import adds and replaces, why it is refused, and the workspace's
// repositories and cards once it is in.
type ImportPreview struct {
	DryRun   bool           `json:"dryRun"`
	Added    []ImportedRepo `json:"added"`
	Replaced []ImportedRepo `json:"replaced"`
	Refused  []string       `json:"refused"`
	Repos    int            `json:"repos"`
	Cards    int            `json:"cards"`
}

// ReadBoard parses one board file. Unknown fields are rejected, so a token key cannot be ignored.
func ReadBoard(r io.Reader) (BoardFile, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBoardBytes+1))
	if err != nil {
		return BoardFile{}, err
	}
	if len(data) > maxBoardBytes {
		return BoardFile{}, Errorf(Invalid, "board file is larger than %d bytes", maxBoardBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var b BoardFile
	if err := dec.Decode(&b); err != nil {
		return BoardFile{}, Errorf(Invalid, "board file: %s", err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return BoardFile{}, Errorf(Invalid, "board file has trailing data")
	}
	return b, nil
}

// WriteBoard writes b as indented JSON.
func WriteBoard(w io.Writer, b BoardFile) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}
