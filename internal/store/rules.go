package store

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"golang.org/x/text/language"
)

// Rules is the normalized .cardout.yaml of one repo.
type Rules struct {
	DefaultBranch string   `json:"defaultBranch"`
	Trailer       string   `json:"trailer"`
	Verify        []string `json:"verify"` // never nil
	MaxRetries    int      `json:"maxRetries"`
	OnMissingAC   bool     `json:"onMissingAc"`
	HandleTime    int      `json:"handleTimeMinutes"`
	MergeInterval int      `json:"mergeIntervalMinutes"`
	MergeLimit    int      `json:"mergeLimit"`
	Visibility    string   `json:"visibility"`   // "public" or "private"
	Parallel      int      `json:"parallel"`     // sub-agents working cards at the same time, 1..8
	AutoMerge     bool     `json:"autoMerge"`    // the agent merges a passed card's pull request itself
	AutoQueuedBy  string   `json:"autoQueuedBy"` // human or any: queued_by that auto passes to card_wait
	Language      string   `json:"language"`     // BCP 47 tag agents write card text in; "" leaves it to them
	Skills        []string `json:"skills"`       // skills every agent invokes, in order, to work a card; never nil
}

// MaxRulesText is the largest .cardout.yaml accepted, in bytes.
const MaxRulesText = 64 << 10

func DefaultRules() Rules {
	return Rules{
		DefaultBranch: "main",
		Trailer:       "Cardout",
		Verify:        []string{},
		MaxRetries:    3,
		OnMissingAC:   true,
		HandleTime:    30,
		MergeInterval: 15,
		MergeLimit:    5,
		Visibility:    "private",
		Parallel:      3,
		AutoMerge:     false,
		AutoQueuedBy:  "human",
		Skills:        []string{},
	}
}

type rulesFile struct {
	Version *int `yaml:"version"`
	Repo    *struct {
		Hash any     `yaml:"hash"` // legacy: the board keeps the hash; any value is accepted and ignored
		Name *string `yaml:"name"`
	} `yaml:"repo"`
	Git *struct {
		DefaultBranch *string `yaml:"default_branch"`
		Trailer       *string `yaml:"trailer"`
	} `yaml:"git"`
	Verify  []string `yaml:"verify"`
	Blocked *struct {
		MaxRetries  *int  `yaml:"max_retries"`
		OnMissingAC *bool `yaml:"on_missing_ac"`
	} `yaml:"blocked"`
	HandleTime *string `yaml:"handle_time"`
	MergeCheck *struct {
		Interval *string `yaml:"interval"`
		Limit    *int    `yaml:"limit"`
	} `yaml:"merge_check"`
	SEO *struct {
		Visibility *string `yaml:"visibility"`
	} `yaml:"seo"`
	Agents *struct {
		Parallel     *int      `yaml:"parallel"`
		AutoMerge    *bool     `yaml:"auto_merge"`
		AutoQueuedBy *string   `yaml:"auto_queued_by"`
		Language     *string   `yaml:"language"`
		Skills       *[]string `yaml:"skills"`
	} `yaml:"agents"`
}

var trailerPattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// languagePattern is the shape of a BCP 47 tag: a 2..3 letter language and hyphenated subtags.
var languagePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8})*$`)

// parseLanguage checks a BCP 47 language tag and returns its canonical form, such as zh-TW.
func parseLanguage(text string) (string, error) {
	if len(text) > 35 || !languagePattern.MatchString(text) {
		return "", fail(Invalid, "agents.language must be a language tag such as en or zh-TW")
	}
	tag, err := language.Parse(text)
	if err != nil || tag == language.Und {
		return "", fail(Invalid, "agents.language must be a language tag such as en or zh-TW")
	}
	return tag.String(), nil
}

// skillPattern is the shape of a skill name such as wisdom:code or plugin/skill.
var skillPattern = regexp.MustCompile(`^[A-Za-z0-9_:/-]{1,100}$`)

// MaxSkills is the most skills agents.skills may list.
const MaxSkills = 20

// parseSkills checks the agents.skills names, keeping their order.
func parseSkills(names []string) ([]string, error) {
	if len(names) > MaxSkills {
		return nil, fail(Invalid, "agents.skills has %d items, the limit is %d", len(names), MaxSkills)
	}
	skills := make([]string, 0, len(names))
	for _, name := range names {
		if !skillPattern.MatchString(name) {
			return nil, fail(Invalid, "agents.skills must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code")
		}
		if slices.Contains(skills, name) {
			return nil, fail(Invalid, "agents.skills lists %s twice", name)
		}
		skills = append(skills, name)
	}
	return skills, nil
}

// ParseRules parses .cardout.yaml text (≤ 64 KiB); errors are *Error{Code: Invalid}.
// repo.hash is legacy and never rejected: yamlHash is its upper-cased value when it is
// 8 hex digits, "" otherwise. The board's hash comes from the git URL, not from the file.
func ParseRules(text []byte) (yamlHash, name string, r Rules, err error) {
	if len(text) > MaxRulesText {
		return "", "", Rules{}, fail(Invalid, "rules are %d bytes, the limit is %d", len(text), MaxRulesText)
	}
	var f rulesFile
	if err := yaml.UnmarshalWithOptions(text, &f, yaml.Strict()); err != nil {
		return "", "", Rules{}, fail(Invalid, "bad rules: %s", yaml.FormatError(err, false, false))
	}
	if f.Version == nil || *f.Version != 1 {
		return "", "", Rules{}, fail(Invalid, "rules version must be 1")
	}
	if f.Repo != nil {
		if s, ok := f.Repo.Hash.(string); ok && hashPattern.MatchString(strings.ToUpper(s)) {
			yamlHash = strings.ToUpper(s)
		}
	}
	if f.Repo != nil && f.Repo.Name != nil {
		if name, err = requireText(*f.Repo.Name, "repo.name", MaxRepoName); err != nil {
			return "", "", Rules{}, err
		}
	}
	r = DefaultRules()
	if f.Git != nil {
		if v := f.Git.DefaultBranch; v != nil {
			if !validBranch(*v) {
				return "", "", Rules{}, fail(Invalid, "git.default_branch must be a safe branch name of [A-Za-z0-9._/-]")
			}
			if err := maxRunes(*v, "git.default_branch", MaxBranch); err != nil {
				return "", "", Rules{}, err
			}
			r.DefaultBranch = *v
		}
		if v := f.Git.Trailer; v != nil {
			if !trailerPattern.MatchString(*v) || utf8.RuneCountInString(*v) > 64 {
				return "", "", Rules{}, fail(Invalid, "git.trailer must be 1..64 of [A-Za-z0-9-]")
			}
			r.Trailer = *v
		}
	}
	if f.Verify != nil {
		if len(f.Verify) > 20 {
			return "", "", Rules{}, fail(Invalid, "verify has %d items, the limit is 20", len(f.Verify))
		}
		for _, cmd := range f.Verify {
			c, err := requireText(cmd, "verify command", 1000)
			if err != nil {
				return "", "", Rules{}, err
			}
			r.Verify = append(r.Verify, c)
		}
	}
	if b := f.Blocked; b != nil {
		if b.MaxRetries != nil {
			if *b.MaxRetries < 1 || *b.MaxRetries > 20 {
				return "", "", Rules{}, fail(Invalid, "blocked.max_retries must be 1..20")
			}
			r.MaxRetries = *b.MaxRetries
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
				return "", "", Rules{}, fail(Invalid, "merge_check.limit must be 1..100")
			}
			r.MergeLimit = *m.Limit
		}
	}
	if f.SEO != nil && f.SEO.Visibility != nil {
		if v := *f.SEO.Visibility; v != "public" && v != "private" {
			return "", "", Rules{}, fail(Invalid, "seo.visibility must be public or private")
		}
		r.Visibility = *f.SEO.Visibility
	}
	if f.Agents != nil && f.Agents.Parallel != nil {
		if *f.Agents.Parallel < 1 || *f.Agents.Parallel > 8 {
			return "", "", Rules{}, fail(Invalid, "agents.parallel must be 1..8")
		}
		r.Parallel = *f.Agents.Parallel
	}
	if f.Agents != nil && f.Agents.AutoMerge != nil {
		r.AutoMerge = *f.Agents.AutoMerge
	}
	if f.Agents != nil && f.Agents.AutoQueuedBy != nil {
		switch *f.Agents.AutoQueuedBy {
		case "human", "any":
			r.AutoQueuedBy = *f.Agents.AutoQueuedBy
		default:
			return "", "", Rules{}, fail(Invalid, "agents.auto_queued_by must be human or any")
		}
	}
	if f.Agents != nil && f.Agents.Language != nil {
		if r.Language, err = parseLanguage(*f.Agents.Language); err != nil {
			return "", "", Rules{}, err
		}
	}
	if f.Agents != nil && f.Agents.Skills != nil {
		if r.Skills, err = parseSkills(*f.Agents.Skills); err != nil {
			return "", "", Rules{}, err
		}
	}
	return yamlHash, name, r, nil
}

// minutes parses a Go duration of whole minutes within lo..hi minutes.
func minutes(text, what string, lo, hi int) (int, error) {
	d, err := time.ParseDuration(text)
	if err != nil || d%time.Minute != 0 || d < time.Duration(lo)*time.Minute || d > time.Duration(hi)*time.Minute {
		return 0, fail(Invalid, "%s must be whole minutes from %dm to %dh", what, lo, hi/60)
	}
	return int(d / time.Minute), nil
}
