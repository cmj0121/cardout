// The rules of a repository: parsing .cardout.yaml, its defaults and merging the two.

package core

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
	"golang.org/x/text/language"
)

// Rules is the normalized .cardout.yaml of one repo.
type Rules struct {
	DefaultBranch string   `json:"defaultBranch"`
	Trailer       string   `json:"trailer"`
	Verify        []string `json:"verify"` // never nil
	MaxRetries    int      `json:"maxRetries"`
	// MaxReviewRounds is how many times a passed card's pull request may get "Request changes"
	// before the card is blocked.
	MaxReviewRounds int      `json:"maxReviewRounds"`
	OnMissingAC     bool     `json:"onMissingAc"`
	HandleTime      int      `json:"handleTimeMinutes"`
	MergeInterval   int      `json:"mergeIntervalMinutes"`
	MergeLimit      int      `json:"mergeLimit"`
	Visibility      string   `json:"visibility"`      // "public" or "private"
	Parallel        int      `json:"parallel"`        // sub-agents working cards at the same time, 1..8
	AutoMerge       bool     `json:"autoMerge"`       // the agent merges a passed card's pull request itself
	MergeMethod     string   `json:"mergeMethod"`     // merge, rebase or squash: how a pull request lands on the default branch
	AutoQueuedBy    string   `json:"autoQueuedBy"`    // human or any: queued_by that auto passes to card_wait
	Language        string   `json:"language"`        // BCP 47 tag agents write card text in; "" leaves it to them
	Skills          []string `json:"skills"`          // skills every agent invokes, in order, to work a card; never nil
	Steps           *Steps   `json:"steps,omitempty"` // who works each step of a card and its skills; nil when none is set
	IssueSync       string   `json:"issueSync"`       // off, linked or all: what is written to the repository's GitHub issues
}

// The values of github.issue_sync.
const (
	IssueSyncOff    = "off"    // nothing is written to GitHub
	IssueSyncLinked = "linked" // comments and the end of a card go to the issue it is linked to
	IssueSyncAll    = "all"    // as linked, and each new card gets an issue
)

// checkIssueSync checks a github.issue_sync value; key names it in the error.
func checkIssueSync(v, key string) error {
	switch v {
	case IssueSyncOff, IssueSyncLinked, IssueSyncAll:
		return nil
	}
	return Errorf(Invalid, "%s must be off, linked or all", key)
}

// MaxRulesText is the largest .cardout.yaml accepted, in bytes.
const MaxRulesText = 64 << 10

// Bounds on what .cardout.yaml may make the YAML library do. Its cost grows with the square of the
// nesting depth, of a long key's children and of some runs of characters (see checkScan), and
// doubles with each level of aliases. A file that sets every key stays far below them.
const (
	maxRulesTokens  = 500 // keys, values and punctuation; comments are free
	maxRulesAliases = 10
	maxRulesBlank   = 100      // blank lines in a row
	maxRulesRescan  = 16 << 20 // bytes the lexer reads again; see checkScan
)

// Sources of a rules sync.
const (
	SourceRemote = "remote" // read by the server
	SourceAgent  = "agent"  // MCP payload; kept while the default branch has no .cardout.yaml
)

func DefaultRules() Rules {
	return Rules{
		DefaultBranch:   "main",
		Trailer:         "Cardout",
		Verify:          []string{},
		MaxRetries:      3,
		MaxReviewRounds: 3,
		OnMissingAC:     true,
		HandleTime:      30,
		MergeInterval:   15,
		MergeLimit:      5,
		Visibility:      "private",
		Parallel:        3,
		AutoMerge:       false,
		MergeMethod:     "merge",
		AutoQueuedBy:    "human",
		Skills:          []string{},
		IssueSync:       IssueSyncLinked,
	}
}

type rulesFile struct {
	Version *int  `yaml:"version"`
	Inherit *bool `yaml:"inherit"` // false: the home defaults never apply; only in a repository's file
	Repo    *struct {
		Hash any     `yaml:"hash"` // legacy: the board keeps the hash; any value is accepted and ignored
		Name *string `yaml:"name"`
	} `yaml:"repo"`
	Git        *rulesGit        `yaml:"git"`
	Verify     *[]string        `yaml:"verify"`
	Blocked    *rulesBlocked    `yaml:"blocked"`
	HandleTime *string          `yaml:"handle_time"`
	MergeCheck *rulesMergeCheck `yaml:"merge_check"`
	SEO        *rulesSEO        `yaml:"seo"`
	Agents     *rulesAgents     `yaml:"agents"`
	GitHub     *rulesGitHub     `yaml:"github"`
}

type rulesGit struct {
	DefaultBranch *string `yaml:"default_branch"`
	Trailer       *string `yaml:"trailer"`
}

type rulesBlocked struct {
	MaxRetries      *int  `yaml:"max_retries"`
	MaxReviewRounds *int  `yaml:"max_review_rounds"`
	OnMissingAC     *bool `yaml:"on_missing_ac"`
}

type rulesMergeCheck struct {
	Interval *string `yaml:"interval"`
	Limit    *int    `yaml:"limit"`
}

type rulesSEO struct {
	Visibility *string `yaml:"visibility"`
}

type rulesAgents struct {
	Parallel     *int      `yaml:"parallel"`
	AutoMerge    *bool     `yaml:"auto_merge"`
	MergeMethod  *string   `yaml:"merge_method"`
	AutoQueuedBy *string   `yaml:"auto_queued_by"`
	Language     *string   `yaml:"language"`
	Skills       *[]string `yaml:"skills"`
	Steps        *Steps    `yaml:"steps"` // its keys are the json tags
}

type rulesGitHub struct {
	IssueSync *string `yaml:"issue_sync"`
}

var trailerPattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// languagePattern is the shape of a BCP 47 tag: a 2..3 letter language and hyphenated subtags.
var languagePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8})*$`)

// parseLanguage checks a BCP 47 language tag and returns its canonical form, such as zh-TW.
func parseLanguage(text string) (string, error) {
	if len(text) > 35 || !languagePattern.MatchString(text) {
		return "", Errorf(Invalid, "agents.language must be a language tag such as en or zh-TW")
	}
	tag, err := language.Parse(text)
	if err != nil || tag == language.Und {
		return "", Errorf(Invalid, "agents.language must be a language tag such as en or zh-TW")
	}
	return tag.String(), nil
}

// skillPattern is the shape of a skill name such as wisdom:code or plugin/skill.
var skillPattern = regexp.MustCompile(`^[A-Za-z0-9_:/-]{1,100}$`)

// checkSkill checks one skill name; key names the list it is in.
func checkSkill(name, key string) error {
	if !skillPattern.MatchString(name) {
		return Errorf(Invalid, "%s must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code", key)
	}
	return nil
}

// MaxSkills is the most skills agents.skills, or a step's skills, may list.
const MaxSkills = 20

// parseSkills checks the skill names listed under key, keeping their order.
func parseSkills(names []string, key string) ([]string, error) {
	if len(names) > MaxSkills {
		return nil, Errorf(Invalid, "%s has %d items, the limit is %d", key, len(names), MaxSkills)
	}
	skills := make([]string, 0, len(names))
	for _, name := range names {
		if err := checkSkill(name, key); err != nil {
			return nil, err
		}
		if slices.Contains(skills, name) {
			return nil, Errorf(Invalid, "%s lists %s twice", key, name)
		}
		skills = append(skills, name)
	}
	return skills, nil
}

// ParseRules parses .cardout.yaml text (≤ 64 KiB); errors are *Error{Code: Invalid}.
// repo.hash is legacy and never rejected: yamlHash is its upper-cased value when it is
// 8 hex digits, "" otherwise. The board's hash comes from the git URL, not from the file.
func ParseRules(text []byte) (yamlHash, name string, r Rules, err error) {
	f, err := parseFile(text)
	if err != nil {
		return "", "", Rules{}, err
	}
	return f.apply()
}

// errBadYAML answers text the YAML library panics on; the panic itself is not the author's to read.
var errBadYAML = Errorf(Invalid, "bad rules: the YAML cannot be read; look for a tag (!name), anchor (&name) or alias (*name) without a value")

// callYAML runs call, which must only call the YAML library, and turns a panic in it into errBadYAML:
// the library dereferences nil on some malformed text, such as a list that is only a tag.
func callYAML(call func()) (err error) {
	defer func() {
		if recover() != nil {
			err = errBadYAML
		}
	}()
	call()
	return nil
}

// checkScan rejects text that is expensive for the lexer, which reads some text again and again:
// the rest of the run at each <, the rest of the line at each tab in double quotes, and a block
// scalar at each blank line that ends it. It counts them wherever they are, as only the lexer
// knows the context; everything else the lexer reads once. Text that is not UTF-8 is refused too:
// each bad byte grows to a three-byte replacement character whenever the lexer copies it.
func checkScan(text []byte) error {
	if !utf8.Valid(text) {
		return Errorf(Invalid, "rules are not valid UTF-8 text; save the file as UTF-8")
	}
	blank, line, run, rescan := -1, 0, 0, 0 // the last line break ends no blank line
	for i := len(text) - 1; i >= 0; i-- {
		c := text[i]
		if c == '\n' || c == '\r' {
			line, run = 0, 0
			if c == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				continue // one line break with the \n
			}
			if blank++; blank > maxRulesBlank {
				return Errorf(Invalid, "rules have more than %d blank lines in a row; remove them", maxRulesBlank)
			}
			continue
		}
		line++
		if c != ' ' && c != '\t' {
			blank = -1
		}
		if c == '\t' {
			rescan += line
		}
		if c != '<' {
			run = 0
			continue
		}
		run++
		rescan += run
	}
	if rescan > maxRulesRescan {
		return Errorf(Invalid, "rules have too many tabs or < characters on long lines; use shorter lines, or spaces for tabs")
	}
	return nil
}

// checkCost rejects text that is expensive to parse. It counts the library's own tokens, so brackets
// inside strings, block scalars and comments do not matter.
func checkCost(text []byte) error {
	if err := checkScan(text); err != nil {
		return err
	}
	var all token.Tokens
	if err := callYAML(func() { all = lexer.Tokenize(string(text)) }); err != nil {
		return err
	}
	tokens, aliases := 0, 0
	for _, tk := range all {
		switch tk.Type {
		case token.CommentType:
			continue
		case token.AliasType:
			aliases++
		}
		tokens++
	}
	if tokens > maxRulesTokens {
		return Errorf(Invalid, "rules have %d YAML tokens (keys, values and punctuation), the limit is %d; remove nested or repeated data", tokens, maxRulesTokens)
	}
	if aliases > maxRulesAliases {
		return Errorf(Invalid, "rules have %d YAML aliases (*name), the limit is %d; write the values out", aliases, maxRulesAliases)
	}
	return nil
}

// parseFile decodes rules text strictly and checks its size, cost and version.
func parseFile(text []byte) (rulesFile, error) {
	if len(text) > MaxRulesText {
		return rulesFile{}, Errorf(Invalid, "rules are %d bytes, the limit is %d", len(text), MaxRulesText)
	}
	if err := checkCost(text); err != nil {
		return rulesFile{}, err
	}
	var f rulesFile
	var bad string
	if err := callYAML(func() {
		if err := yaml.UnmarshalWithOptions(text, &f, yaml.Strict()); err != nil {
			bad = yaml.FormatError(err, false, false)
		}
	}); err != nil {
		return rulesFile{}, err
	}
	if bad != "" {
		return rulesFile{}, Errorf(Invalid, "bad rules: %s", bad)
	}
	if f.Version == nil || *f.Version != 1 {
		return rulesFile{}, Errorf(Invalid, "rules version must be 1")
	}
	return f, nil
}

// apply checks every key the file sets and lays them over the built-in defaults.
func (f rulesFile) apply() (yamlHash, name string, r Rules, err error) {
	if f.Repo != nil {
		if s, ok := f.Repo.Hash.(string); ok && ValidHash(strings.ToUpper(s)) {
			yamlHash = strings.ToUpper(s)
		}
	}
	if f.Repo != nil && f.Repo.Name != nil {
		if name, err = RequireText(*f.Repo.Name, "repo.name", MaxRepoName); err != nil {
			return "", "", Rules{}, err
		}
	}
	r = DefaultRules()
	if f.Git != nil {
		if v := f.Git.DefaultBranch; v != nil {
			if !validBranch(*v) {
				return "", "", Rules{}, Errorf(Invalid, "git.default_branch must be a safe branch name of [A-Za-z0-9._/-]")
			}
			if err := CheckLength(*v, "git.default_branch", MaxBranch); err != nil {
				return "", "", Rules{}, err
			}
			r.DefaultBranch = *v
		}
		if v := f.Git.Trailer; v != nil {
			if !trailerPattern.MatchString(*v) || utf8.RuneCountInString(*v) > 64 {
				return "", "", Rules{}, Errorf(Invalid, "git.trailer must be 1..64 of [A-Za-z0-9-]")
			}
			r.Trailer = *v
		}
	}
	if f.Verify != nil {
		if len(*f.Verify) > 20 {
			return "", "", Rules{}, Errorf(Invalid, "verify has %d items, the limit is 20", len(*f.Verify))
		}
		for _, cmd := range *f.Verify {
			c, err := RequireText(cmd, "verify command", 1000)
			if err != nil {
				return "", "", Rules{}, err
			}
			r.Verify = append(r.Verify, c)
		}
	}
	if b := f.Blocked; b != nil {
		if b.MaxRetries != nil {
			if *b.MaxRetries < 1 || *b.MaxRetries > 20 {
				return "", "", Rules{}, Errorf(Invalid, "blocked.max_retries must be 1..20")
			}
			r.MaxRetries = *b.MaxRetries
		}
		if b.MaxReviewRounds != nil {
			if *b.MaxReviewRounds < 1 || *b.MaxReviewRounds > 20 {
				return "", "", Rules{}, Errorf(Invalid, "blocked.max_review_rounds must be 1..20")
			}
			r.MaxReviewRounds = *b.MaxReviewRounds
		}
		if b.OnMissingAC != nil {
			r.OnMissingAC = *b.OnMissingAC
		}
	}
	if f.HandleTime != nil {
		if r.HandleTime, err = minutes(*f.HandleTime, "handle_time", 5, 24*60); err != nil {
			return "", "", Rules{}, err
		}
	}
	if m := f.MergeCheck; m != nil {
		if m.Interval != nil {
			if r.MergeInterval, err = minutes(*m.Interval, "merge_check.interval", 1, 24*60); err != nil {
				return "", "", Rules{}, err
			}
		}
		if m.Limit != nil {
			if *m.Limit < 1 || *m.Limit > 100 {
				return "", "", Rules{}, Errorf(Invalid, "merge_check.limit must be 1..100")
			}
			r.MergeLimit = *m.Limit
		}
	}
	if f.SEO != nil && f.SEO.Visibility != nil {
		if v := *f.SEO.Visibility; v != "public" && v != "private" {
			return "", "", Rules{}, Errorf(Invalid, "seo.visibility must be public or private")
		}
		r.Visibility = *f.SEO.Visibility
	}
	if f.Agents != nil && f.Agents.Parallel != nil {
		if *f.Agents.Parallel < 1 || *f.Agents.Parallel > 8 {
			return "", "", Rules{}, Errorf(Invalid, "agents.parallel must be 1..8")
		}
		r.Parallel = *f.Agents.Parallel
	}
	if f.Agents != nil && f.Agents.AutoMerge != nil {
		r.AutoMerge = *f.Agents.AutoMerge
	}
	if f.Agents != nil && f.Agents.MergeMethod != nil {
		switch *f.Agents.MergeMethod {
		case "merge", "rebase", "squash":
			r.MergeMethod = *f.Agents.MergeMethod
		default:
			return "", "", Rules{}, Errorf(Invalid, "agents.merge_method must be merge, rebase or squash")
		}
	}
	if f.Agents != nil && f.Agents.AutoQueuedBy != nil {
		switch *f.Agents.AutoQueuedBy {
		case "human", "any":
			r.AutoQueuedBy = *f.Agents.AutoQueuedBy
		default:
			return "", "", Rules{}, Errorf(Invalid, "agents.auto_queued_by must be human or any")
		}
	}
	if f.Agents != nil && f.Agents.Language != nil {
		if r.Language, err = parseLanguage(*f.Agents.Language); err != nil {
			return "", "", Rules{}, err
		}
	}
	if f.Agents != nil && f.Agents.Skills != nil {
		if r.Skills, err = parseSkills(*f.Agents.Skills, "agents.skills"); err != nil {
			return "", "", Rules{}, err
		}
	}
	if f.Agents != nil {
		if r.Steps, err = CheckSteps(f.Agents.Steps, "agents.steps"); err != nil {
			return "", "", Rules{}, err
		}
	}
	if f.GitHub != nil && f.GitHub.IssueSync != nil {
		if err := checkIssueSync(*f.GitHub.IssueSync, "github.issue_sync"); err != nil {
			return "", "", Rules{}, err
		}
		r.IssueSync = *f.GitHub.IssueSync
	}
	return yamlHash, name, r, nil
}

// minutes parses a Go duration of whole minutes within lo..hi minutes.
func minutes(text, what string, lo, hi int) (int, error) {
	d, err := time.ParseDuration(text)
	if err != nil || d%time.Minute != 0 || d < time.Duration(lo)*time.Minute || d > time.Duration(hi)*time.Minute {
		return 0, Errorf(Invalid, "%s must be whole minutes from %dm to %dh", what, lo, hi/60)
	}
	return int(d / time.Minute), nil
}

// Where one rules key in force comes from.
const (
	FromBuiltIn = "built-in" // no file sets it
	FromHome    = "home"     // the agent's home ~/.cardout.yaml, sent as repo_sync's defaults_yaml
	FromRepo    = "repo"     // the repository's .cardout.yaml
)

// RuleKeys are the .cardout.yaml keys a source is reported for, in file order.
var RuleKeys = []string{
	"git.default_branch", "git.trailer", "verify", "blocked.max_retries", "blocked.max_review_rounds",
	"blocked.on_missing_ac", "handle_time", "merge_check.interval", "merge_check.limit", "seo.visibility", "agents.parallel",
	"agents.auto_merge", "agents.merge_method", "agents.auto_queued_by", "agents.language", "agents.skills",
	"agents.steps.plan", "agents.steps.process", "agents.steps.verify",
	"github.issue_sync",
}

// sets reports which RuleKeys the file sets.
func (f rulesFile) sets() map[string]bool {
	m := map[string]bool{"verify": f.Verify != nil, "handle_time": f.HandleTime != nil}
	if g := f.Git; g != nil {
		m["git.default_branch"], m["git.trailer"] = g.DefaultBranch != nil, g.Trailer != nil
	}
	if b := f.Blocked; b != nil {
		m["blocked.max_retries"], m["blocked.on_missing_ac"] = b.MaxRetries != nil, b.OnMissingAC != nil
		m["blocked.max_review_rounds"] = b.MaxReviewRounds != nil
	}
	if c := f.MergeCheck; c != nil {
		m["merge_check.interval"], m["merge_check.limit"] = c.Interval != nil, c.Limit != nil
	}
	if f.SEO != nil {
		m["seo.visibility"] = f.SEO.Visibility != nil
	}
	if a := f.Agents; a != nil {
		m["agents.parallel"], m["agents.auto_merge"] = a.Parallel != nil, a.AutoMerge != nil
		m["agents.auto_queued_by"], m["agents.language"] = a.AutoQueuedBy != nil, a.Language != nil
		m["agents.skills"], m["agents.merge_method"] = a.Skills != nil, a.MergeMethod != nil
		for _, step := range []string{StepPlan, StepProcess, StepVerify} {
			m["agents.steps."+step] = a.Steps.of(step) != nil
		}
	}
	if g := f.GitHub; g != nil {
		m["github.issue_sync"] = g.IssueSync != nil
	}
	return m
}

// over returns repo when it is set, else home.
func over[T any](home, repo *T) *T {
	if repo != nil {
		return repo
	}
	return home
}

// both merges two optional maps of keys with m when both are set.
func both[T any](home, repo *T, m func(h, r T) T) *T {
	if home == nil || repo == nil {
		return over(home, repo)
	}
	v := m(*home, *repo)
	return &v
}

// overlay lays repo over home key by key: maps merge level by level, a list replaces the whole list.
func overlay(home, repo rulesFile) rulesFile {
	out := repo
	out.Verify = over(home.Verify, repo.Verify)
	out.HandleTime = over(home.HandleTime, repo.HandleTime)
	out.Git = both(home.Git, repo.Git, func(h, r rulesGit) rulesGit {
		return rulesGit{DefaultBranch: over(h.DefaultBranch, r.DefaultBranch), Trailer: over(h.Trailer, r.Trailer)}
	})
	out.Blocked = both(home.Blocked, repo.Blocked, func(h, r rulesBlocked) rulesBlocked {
		return rulesBlocked{
			MaxRetries: over(h.MaxRetries, r.MaxRetries), MaxReviewRounds: over(h.MaxReviewRounds, r.MaxReviewRounds),
			OnMissingAC: over(h.OnMissingAC, r.OnMissingAC),
		}
	})
	out.MergeCheck = both(home.MergeCheck, repo.MergeCheck, func(h, r rulesMergeCheck) rulesMergeCheck {
		return rulesMergeCheck{Interval: over(h.Interval, r.Interval), Limit: over(h.Limit, r.Limit)}
	})
	out.SEO = both(home.SEO, repo.SEO, func(h, r rulesSEO) rulesSEO {
		return rulesSEO{Visibility: over(h.Visibility, r.Visibility)}
	})
	out.Agents = both(home.Agents, repo.Agents, func(h, r rulesAgents) rulesAgents {
		return rulesAgents{
			Parallel: over(h.Parallel, r.Parallel), AutoMerge: over(h.AutoMerge, r.AutoMerge),
			AutoQueuedBy: over(h.AutoQueuedBy, r.AutoQueuedBy), Language: over(h.Language, r.Language),
			Skills: over(h.Skills, r.Skills), MergeMethod: over(h.MergeMethod, r.MergeMethod),
			// A step is one unit, as a list is: the repository's replaces the home file's whole.
			Steps: both(h.Steps, r.Steps, func(h, r Steps) Steps {
				return Steps{Plan: over(h.Plan, r.Plan), Process: over(h.Process, r.Process), Verify: over(h.Verify, r.Verify)}
			}),
		}
	})
	out.GitHub = both(home.GitHub, repo.GitHub, func(h, r rulesGitHub) rulesGitHub {
		return rulesGitHub{IssueSync: over(h.IssueSync, r.IssueSync)}
	})
	return out
}

// defaultsFile names the home defaults in their errors.
const defaultsFile = "defaults_yaml (the agent's ~/.cardout.yaml or ~/.cardout.yml)"

// ParseDefaults checks the home defaults text on its own; errors are *Error{Code: Invalid}
// naming the file and the key. The file takes every key a repository's does but repo and inherit.
func ParseDefaults(text []byte) error {
	_, err := parseDefaults(text)
	return err
}

func parseDefaults(text []byte) (rulesFile, error) {
	f, err := parseFile(text)
	switch {
	case err != nil:
	case f.Repo != nil:
		err = Errorf(Invalid, "repo applies only to a repository's .cardout.yaml")
	case f.Inherit != nil:
		err = Errorf(Invalid, "inherit applies only to a repository's .cardout.yaml")
	default:
		_, _, _, err = f.apply()
	}
	if err != nil {
		return rulesFile{}, Errorf(Invalid, "%s: %s", defaultsFile, err.Error())
	}
	return f, nil
}

// MergeRules builds the rules in force from the built-in defaults, the home defaults (nil = none)
// and the repository's .cardout.yaml (nil = no file), each over the one before, and reports
// each of RuleKeys' source. A repository file with inherit: false leaves the home defaults out.
// The repository file's errors read as ParseRules'; the home defaults' as ParseDefaults'.
func MergeRules(defaults, text []byte) (yamlHash, name string, r Rules, sources map[string]string, err error) {
	one := 1
	repo := rulesFile{Version: &one}
	if text != nil {
		if repo, err = parseFile(text); err != nil {
			return "", "", Rules{}, nil, err
		}
		if _, _, _, err = repo.apply(); err != nil {
			return "", "", Rules{}, nil, err
		}
	}
	f, home := repo, rulesFile{}
	inherit := defaults != nil && (repo.Inherit == nil || *repo.Inherit)
	if inherit {
		if home, err = parseDefaults(defaults); err != nil {
			return "", "", Rules{}, nil, err
		}
		f = overlay(home, repo)
	}
	if yamlHash, name, r, err = f.apply(); err != nil {
		return "", "", Rules{}, nil, err
	}
	fromRepo, fromHome := repo.sets(), home.sets()
	sources = make(map[string]string, len(RuleKeys))
	for _, k := range RuleKeys {
		switch {
		case fromRepo[k]:
			sources[k] = FromRepo
		case fromHome[k]:
			sources[k] = FromHome
		default:
			sources[k] = FromBuiltIn
		}
	}
	return yamlHash, name, r, sources, nil
}

// BuiltInSources is RulesSources for a repository never synced.
func BuiltInSources() map[string]string {
	m := make(map[string]string, len(RuleKeys))
	for _, k := range RuleKeys {
		m[k] = FromBuiltIn
	}
	return m
}
