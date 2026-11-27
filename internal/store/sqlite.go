package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	pragmas    = "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	timeLayout = "2006-01-02T15:04:05.000Z"
	cardCols   = "key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at"
)

var hashPattern = regexp.MustCompile(`^[0-9A-F]{8}$`)

// SQLite is the Store backed by a single SQLite file.
type SQLite struct {
	db         *sql.DB
	migrations *goose.Provider
	now        func() time.Time
}

var _ Store = (*SQLite)(nil)

type Option func(*SQLite)

// WithClock replaces the clock used for event and card timestamps.
func WithClock(now func() time.Time) Option {
	return func(s *SQLite) { s.now = now }
}

// OpenSQLite opens the database at path, applies the pragmas and migrates it.
// A missing file is created 0600; SQLite gives its -wal and -shm files the same mode.
func OpenSQLite(ctx context.Context, path string, opts ...Option) (*SQLite, error) {
	if err := createPrivate(path); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: pragmas}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		db.Close()
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}
	if _, err := p.Up(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	s := &SQLite{db: db, migrations: p, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
}

// createPrivate creates path with mode 0600 unless it already exists.
func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	return f.Close()
}

// SchemaVersion returns the latest applied migration version.
func (s *SQLite) SchemaVersion(ctx context.Context) (int64, error) {
	return s.migrations.GetDBVersion(ctx)
}

func (s *SQLite) Close() error { return s.db.Close() }

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func fail(code Code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// requireText trims text and rejects it when empty or longer than max runes.
func requireText(text, what string, max int) (string, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return "", fail(Invalid, "%s is required", what)
	}
	return t, maxRunes(t, what, max)
}

// maxRunes rejects text whose trimmed form is longer than max runes.
func maxRunes(text, what string, max int) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(text)); n > max {
		return fail(Invalid, "%s is %d characters, the limit is %d", what, n, max)
	}
	return nil
}

func checkAC(ac []string) error {
	if len(ac) > MaxACItems {
		return fail(Invalid, "ac has %d items, the limit is %d", len(ac), MaxACItems)
	}
	for i, item := range ac {
		if err := maxRunes(item, fmt.Sprintf("ac item %d", i+1), MaxACItem); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLite) stamp() string { return s.now().UTC().Format(timeLayout) }

// write runs fn in one write transaction.
func (s *SQLite) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *SQLite) ListRepos(ctx context.Context) ([]Repo, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT hash, name, next_id FROM repos ORDER BY name, hash")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Repo{}
	for rows.Next() {
		var r Repo
		if err := rows.Scan(&r.Hash, &r.Name, &r.NextID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLite) CreateRepo(ctx context.Context, in NewRepo) (Repo, error) {
	hash := in.Hash
	if hash == "" {
		b := make([]byte, 4)
		if _, err := rand.Read(b); err != nil {
			return Repo{}, err
		}
		hash = strings.ToUpper(hex.EncodeToString(b))
	}
	if !hashPattern.MatchString(hash) {
		return Repo{}, fail(Invalid, "bad repository hash %s", hash)
	}
	name, err := requireText(in.Name, "name", MaxRepoName)
	if err != nil {
		return Repo{}, err
	}
	repo := Repo{Hash: hash, Name: name, NextID: 1}
	err = s.write(ctx, func(tx *sql.Tx) error {
		ok, err := repoExists(ctx, tx, hash)
		if err != nil {
			return err
		}
		if ok {
			return fail(Conflict, "repository %s already exists", hash)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO repos (hash, name, next_id) VALUES (?, ?, 1)", hash, name)
		return err
	})
	if err != nil {
		return Repo{}, err
	}
	return repo, nil
}

func repoExists(ctx context.Context, q querier, hash string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM repos WHERE hash = ?", hash).Scan(&n)
	return n > 0, err
}

func mustRepo(ctx context.Context, q querier, hash string) error {
	ok, err := repoExists(ctx, q, hash)
	if err != nil {
		return err
	}
	if !ok {
		return fail(Invalid, "unknown repository %s", hash)
	}
	return nil
}

func (s *SQLite) ListCards(ctx context.Context, f CardFilter) ([]Card, error) {
	if err := mustRepo(ctx, s.db, f.Repo); err != nil {
		return nil, err
	}
	for _, v := range f.Status {
		if !slices.Contains(Statuses, v) {
			return nil, fail(Invalid, "bad status %s", v)
		}
	}
	for _, v := range f.Type {
		if !slices.Contains(Types, v) {
			return nil, fail(Invalid, "bad type %s", v)
		}
	}
	cards, err := ranked(ctx, s.db, f.Repo)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	for _, c := range cards {
		if (len(f.Status) == 0 || slices.Contains(f.Status, c.Status)) &&
			(len(f.Type) == 0 || slices.Contains(f.Type, c.Type)) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *SQLite) Counts(ctx context.Context, repo string) (map[string]int, error) {
	if err := mustRepo(ctx, s.db, repo); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(Statuses))
	for _, st := range Statuses {
		out[st] = 0
	}
	rows, err := s.db.QueryContext(ctx, "SELECT status, count(*) FROM cards WHERE repo = ? GROUP BY status", repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

func (s *SQLite) GetCard(ctx context.Context, key string) (Card, error) {
	return mustFind(ctx, s.db, key)
}

func (s *SQLite) Ancestors(ctx context.Context, key string) ([]Card, error) {
	c, err := mustFind(ctx, s.db, key)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	for c.Parent != nil {
		if c, err = mustFind(ctx, s.db, *c.Parent); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	slices.Reverse(out)
	return out, nil
}

func (s *SQLite) Tree(ctx context.Context, key string) (Node, error) {
	root, err := mustFind(ctx, s.db, key)
	if err != nil {
		return Node{}, err
	}
	cards, err := ranked(ctx, s.db, root.Repo)
	if err != nil {
		return Node{}, err
	}
	children := make(map[string][]Card)
	for _, c := range cards {
		if c.Parent != nil {
			children[*c.Parent] = append(children[*c.Parent], c)
		}
	}
	var build func(Card) Node
	build = func(c Card) Node {
		n := Node{Card: c, Children: make([]Node, 0, len(children[c.Key]))}
		for _, child := range children[c.Key] {
			n.Children = append(n.Children, build(child))
		}
		return n
	}
	return build(root), nil
}

func (s *SQLite) CreateCard(ctx context.Context, in NewCard, by Actor) (Card, error) {
	place := in.Place
	if place == "" {
		place = "bottom"
	}
	var card Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		var nextID int
		err := tx.QueryRowContext(ctx, "SELECT next_id FROM repos WHERE hash = ?", in.Repo).Scan(&nextID)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(Invalid, "unknown repository %s", in.Repo)
		}
		if err != nil {
			return err
		}
		if !slices.Contains(Types, in.Type) {
			return fail(Invalid, "bad type %s", in.Type)
		}
		if place != "top" && place != "bottom" {
			return fail(Invalid, "bad place %s", place)
		}
		subject, err := requireText(in.Subject, "subject", MaxSubject)
		if err != nil {
			return err
		}
		if err := maxRunes(in.Summary, "summary", MaxSummary); err != nil {
			return err
		}
		if err := checkAC(in.AC); err != nil {
			return err
		}
		if in.Parent != nil {
			p, err := mustFind(ctx, tx, *in.Parent)
			if err != nil {
				return err
			}
			if p.Repo != in.Repo {
				return fail(CrossRepo, "parent must be in the same repository")
			}
		}
		order, err := rankedKeys(ctx, tx, in.Repo)
		if err != nil {
			return err
		}
		ac := in.AC
		if ac == nil {
			ac = []string{}
		}
		acJSON, err := json.Marshal(ac)
		if err != nil {
			return err
		}
		at := s.stamp()
		key := fmt.Sprintf("CO-%s-%d", in.Repo, nextID)
		if _, err := tx.ExecContext(ctx, "UPDATE repos SET next_id = next_id + 1 WHERE hash = ?", in.Repo); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank, created_at, updated_at) VALUES (?, ?, ?, ?, 'initial', ?, ?, ?, ?, 0, ?, ?)",
			key, in.Repo, nextID, in.Type, subject, in.Summary, string(acJSON), in.Parent, at, at)
		if err != nil {
			return err
		}
		if err := logEvent(ctx, tx, key, at, by, "created", "Created "+in.Type, "", ""); err != nil {
			return err
		}
		if place == "top" {
			order = append([]string{key}, order...)
		} else {
			order = append(order, key)
		}
		if err := renumber(ctx, tx, order); err != nil {
			return err
		}
		card, err = mustFind(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQLite) UpdateCard(ctx context.Context, key string, p CardPatch, by Actor) (Card, error) {
	var card Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		c, err := mustFind(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status == "merged" || c.Status == "closed" {
			return fail(Forbidden, "cannot edit a %s card", c.Status)
		}
		var changed []string
		next := c
		if p.Subject != nil {
			subject, err := requireText(*p.Subject, "subject", MaxSubject)
			if err != nil {
				return err
			}
			if subject != c.Subject {
				next.Subject = subject
				changed = append(changed, "subject")
			}
		}
		if p.Summary != nil {
			if err := maxRunes(*p.Summary, "summary", MaxSummary); err != nil {
				return err
			}
		}
		if p.Summary != nil && *p.Summary != c.Summary {
			next.Summary = *p.Summary
			changed = append(changed, "summary")
		}
		if p.AC != nil {
			ac := *p.AC
			if err := checkAC(ac); err != nil {
				return err
			}
			if ac == nil {
				ac = []string{}
			}
			if !slices.Equal(ac, c.AC) {
				next.AC = ac
				changed = append(changed, "ac")
			}
		}
		if p.Type != nil {
			if !slices.Contains(Types, *p.Type) {
				return fail(Invalid, "bad type %s", *p.Type)
			}
			if *p.Type != c.Type {
				next.Type = *p.Type
				changed = append(changed, "type")
			}
		}
		if p.SetParent {
			if p.Parent != nil {
				if err := checkParent(ctx, tx, c, *p.Parent); err != nil {
					return err
				}
			}
			if !equalPtr(p.Parent, c.Parent) {
				next.Parent = p.Parent
				changed = append(changed, "parent")
			}
		}
		if len(changed) == 0 {
			card = c
			return nil
		}
		acJSON, err := json.Marshal(next.AC)
		if err != nil {
			return err
		}
		at := s.stamp()
		_, err = tx.ExecContext(ctx,
			"UPDATE cards SET subject = ?, summary = ?, ac = ?, type = ?, parent = ?, updated_at = ? WHERE key = ?",
			next.Subject, next.Summary, string(acJSON), next.Type, next.Parent, at, key)
		if err != nil {
			return err
		}
		for _, field := range changed {
			if err := logEvent(ctx, tx, key, at, by, "edit", "Changed "+field, "", ""); err != nil {
				return err
			}
		}
		card, err = mustFind(ctx, tx, key)
		return err
	})
	return card, err
}

// checkParent rejects a parent in another repo or one that would close a cycle.
func checkParent(ctx context.Context, q querier, c Card, parent string) error {
	if parent == c.Key {
		return fail(Invalid, "a card cannot be its own parent")
	}
	p, err := mustFind(ctx, q, parent)
	if err != nil {
		return err
	}
	if p.Repo != c.Repo {
		return fail(CrossRepo, "parent must be in the same repository")
	}
	for p.Parent != nil {
		if *p.Parent == c.Key {
			return fail(Invalid, "parent %s would create a cycle", parent)
		}
		if p, err = mustFind(ctx, q, *p.Parent); err != nil {
			return err
		}
	}
	return nil
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *SQLite) MoveCard(ctx context.Context, key string, t Target, by Actor) ([]Card, error) {
	var out []Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		c, err := mustFind(ctx, tx, key)
		if err != nil {
			return err
		}
		if (t.Before == "") == (t.After == "") {
			return fail(Invalid, "give exactly one of before or after")
		}
		anchorKey, where := t.Before, "before"
		if t.After != "" {
			anchorKey, where = t.After, "after"
		}
		if anchorKey == key {
			return fail(Invalid, "cannot move a card onto itself")
		}
		anchor, err := mustFind(ctx, tx, anchorKey)
		if err != nil {
			return err
		}
		if anchor.Repo != c.Repo {
			return fail(CrossRepo, "cards are in different repositories")
		}
		order, err := rankedKeys(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		order = slices.DeleteFunc(order, func(k string) bool { return k == key })
		at := slices.Index(order, anchorKey)
		if where == "after" {
			at++
		}
		order = slices.Insert(order, at, key)
		if err := renumber(ctx, tx, order); err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "reorder", "Moved "+where+" "+anchorKey, "", ""); err != nil {
			return err
		}
		out, err = ranked(ctx, tx, c.Repo)
		return err
	})
	return out, err
}

func (s *SQLite) Comment(ctx context.Context, key, text string, by Actor) (Card, error) {
	var card Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		if _, err := mustFind(ctx, tx, key); err != nil {
			return err
		}
		body, err := requireText(text, "comment", MaxEventText)
		if err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "comment", body, "", ""); err != nil {
			return err
		}
		card, err = mustFind(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQLite) CloseCard(ctx context.Context, key, text string, by Actor) (Card, error) {
	var card Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		c, err := mustFind(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status == "merged" || c.Status == "closed" {
			return fail(Forbidden, "cannot close a %s card", c.Status)
		}
		reason, err := requireText(text, "reason", MaxEventText)
		if err != nil {
			return err
		}
		if card, err = s.setStatus(ctx, tx, c, "closed", "close", reason, by); err != nil {
			return err
		}
		return nil
	})
	return card, err
}

func (s *SQLite) Unblock(ctx context.Context, key, to, text string, by Actor) (Card, error) {
	var card Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		c, err := mustFind(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status != "blocked" {
			return fail(Forbidden, "only a blocked card can be unblocked")
		}
		if !slices.Contains(Statuses, to) || to == "merged" || to == "blocked" {
			return fail(Invalid, "cannot unblock to %s", to)
		}
		reason, err := requireText(text, "reason", MaxEventText)
		if err != nil {
			return err
		}
		if card, err = s.setStatus(ctx, tx, c, to, "status", reason, by); err != nil {
			return err
		}
		return nil
	})
	return card, err
}

func (s *SQLite) setStatus(ctx context.Context, tx *sql.Tx, c Card, to, kind, text string, by Actor) (Card, error) {
	_, err := tx.ExecContext(ctx, "UPDATE cards SET status = ?, pick_at = NULL, pick_agent = NULL WHERE key = ?", to, c.Key)
	if err != nil {
		return Card{}, err
	}
	if err := s.touch(ctx, tx, c.Key, by, kind, text, c.Status, to); err != nil {
		return Card{}, err
	}
	return mustFind(ctx, tx, c.Key)
}

// touch logs one event and sets the card's updated_at to its time.
func (s *SQLite) touch(ctx context.Context, tx *sql.Tx, key string, by Actor, kind, text, from, to string) error {
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, "UPDATE cards SET updated_at = ? WHERE key = ?", at, key); err != nil {
		return err
	}
	return logEvent(ctx, tx, key, at, by, kind, text, from, to)
}

func logEvent(ctx context.Context, tx *sql.Tx, key, at string, by Actor, kind, text, from, to string) error {
	_, err := tx.ExecContext(ctx,
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		key, at, by.Kind, by.Name, kind, text, nullable(from), nullable(to))
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func rankedKeys(ctx context.Context, q querier, repo string) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT key FROM cards WHERE repo = ? ORDER BY rank, id", repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func renumber(ctx context.Context, tx *sql.Tx, order []string) error {
	for i, k := range order {
		if _, err := tx.ExecContext(ctx, "UPDATE cards SET rank = ? WHERE key = ? AND rank <> ?", i, k, i); err != nil {
			return err
		}
	}
	return nil
}

func mustFind(ctx context.Context, q querier, key string) (Card, error) {
	cards, err := loadCards(ctx, q, "key = ?", key)
	if err != nil {
		return Card{}, err
	}
	if len(cards) == 0 {
		return Card{}, fail(NotFound, "card %s not found", key)
	}
	return cards[0], nil
}

func ranked(ctx context.Context, q querier, repo string) ([]Card, error) {
	return loadCards(ctx, q, "repo = ?", repo)
}

// loadCards returns the cards matching where in rank order, each with its activity.
func loadCards(ctx context.Context, q querier, where string, args ...any) ([]Card, error) {
	cards, err := scanCards(ctx, q, "SELECT "+cardCols+" FROM cards WHERE "+where+" ORDER BY rank, id", args...)
	if err != nil {
		return nil, err
	}
	index := make(map[string]int, len(cards))
	for i, c := range cards {
		index[c.Key] = i
	}
	rows, err := q.QueryContext(ctx,
		"SELECT card, at, actor_kind, actor_name, kind, text, from_status, to_status FROM activity WHERE card IN (SELECT key FROM cards WHERE "+where+") ORDER BY seq",
		args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var e Event
		var from, to sql.NullString
		if err := rows.Scan(&key, &e.At, &e.Actor.Kind, &e.Actor.Name, &e.Kind, &e.Text, &from, &to); err != nil {
			return nil, err
		}
		e.From, e.To = from.String, to.String
		i := index[key]
		cards[i].Activity = append(cards[i].Activity, e)
	}
	return cards, rows.Err()
}

func scanCards(ctx context.Context, q querier, query string, args ...any) ([]Card, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cards := []Card{}
	for rows.Next() {
		var c Card
		var ac string
		var pickAt, pickAgent sql.NullString
		if err := rows.Scan(&c.Key, &c.Repo, &c.ID, &c.Type, &c.Status, &c.Subject, &c.Summary, &ac,
			&c.Parent, &c.Rank, &pickAt, &pickAgent, &c.Branch, &c.PR, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(ac), &c.AC); err != nil {
			return nil, fmt.Errorf("card %s ac: %w", c.Key, err)
		}
		if c.AC == nil {
			c.AC = []string{}
		}
		if pickAt.Valid {
			c.Pick = &Pick{At: pickAt.String, Agent: pickAgent.String}
		}
		c.Activity = []Event{}
		cards = append(cards, c)
	}
	return cards, rows.Err()
}
