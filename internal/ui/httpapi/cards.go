// The card routes: listing, filing, changing and moving cards through their statuses.

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/mcpapi"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// listCards answers a page of a repository's cards (?limit=, 1..core.MaxCardPage, else
// core.DefaultCardPage) after ?cursor=, as a JSON array; a page with more after it names the
// cursor of the next in X-Next-Cursor and a Link rel="next" keeping every other parameter.
func (a *api) listCards(c *gin.Context) {
	limit, err := pageLimit(c, core.MaxCardPage)
	if err != nil {
		a.fail(c, err)
		return
	}
	page, err := a.st.ListCardsPage(c.Request.Context(), core.CardFilter{
		Repo:    c.Param("hash"),
		Status:  c.QueryArray("status"),
		Type:    c.QueryArray("type"),
		Query:   c.Query("q"),
		Touched: c.QueryArray("touched"),
		Parent:  c.Query("parent"),
	}, limit, c.Query("cursor"))
	if err == nil && page.Next != "" {
		q := c.Request.URL.Query()
		q.Set("cursor", page.Next)
		c.Header("X-Next-Cursor", page.Next)
		c.Header("Link", "<"+c.Request.URL.EscapedPath()+"?"+q.Encode()+`>; rel="next"`)
	}
	respond(a, c, http.StatusOK, page.Cards, err)
}

func (a *api) createCard(c *gin.Context) {
	var in struct {
		Type      string          `json:"type"`
		Subject   string          `json:"subject"`
		Summary   string          `json:"summary"`
		AC        []string        `json:"ac"`
		Parent    *string         `json:"parent"`
		Agent     *string         `json:"agent"`
		Model     *string         `json:"model"`
		Steps     *mcpapi.StepsIn `json:"steps"`
		DependsOn []string        `json:"dependsOn"`
		Routine   bool            `json:"routine"`
		Place     string          `json:"place"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.CreateCard(c.Request.Context(), core.NewCard{
		Repo:      c.Param("hash"),
		Type:      in.Type,
		Subject:   in.Subject,
		Summary:   in.Summary,
		AC:        in.AC,
		Parent:    in.Parent,
		Agent:     in.Agent,
		Model:     in.Model,
		Steps:     in.Steps.Store(),
		DependsOn: in.DependsOn,
		Routine:   in.Routine,
		Place:     in.Place,
	}, reqctx.Actor(c))
	respond(a, c, http.StatusCreated, card, err)
}

// resolveKey turns a short :key CO-<ID> into its full key, in the ?repo= repository when given.
func (a *api) resolveKey(c *gin.Context) {
	key, err := a.st.ResolveKey(c.Request.Context(), c.Param("key"), c.Query("repo"))
	if err != nil {
		a.fail(c, err)
		return
	}
	for i := range c.Params {
		if c.Params[i].Key == "key" {
			c.Params[i].Value = key
		}
	}
}

func (a *api) getCard(c *gin.Context) {
	card, err := a.st.GetCard(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) updateCard(c *gin.Context) {
	p, err := bindPatch(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.UpdateCard(c.Request.Context(), c.Param("key"), p, reqctx.Actor(c))
	respond(a, c, http.StatusOK, card, err)
}

// clearable returns the value and Set flag of a patch field that null clears, or nils.
func clearable(p *core.CardPatch, name string) (**string, *bool) {
	switch name {
	case "parent":
		return &p.Parent, &p.SetParent
	case "branch":
		return &p.Branch, &p.SetBranch
	case "pr":
		return &p.PR, &p.SetPR
	case "agent":
		return &p.Agent, &p.SetAgent
	case "model":
		return &p.Model, &p.SetModel
	case "stackedOn":
		return &p.StackedOn, &p.SetStackedOn
	}
	return nil, nil
}

// bindPatch decodes a PATCH body; only "parent", "branch", "pr", "agent", "model", "steps" and "stackedOn" may
// be null (null clears them).
func bindPatch(c *gin.Context) (core.CardPatch, error) {
	var p core.CardPatch
	fields, err := reqctx.DecodeObject(c)
	if err != nil {
		return p, err
	}
	for name, raw := range fields {
		if nullable, set := clearable(&p, name); set != nil {
			*set = true
			if err := json.Unmarshal(raw, nullable); err != nil {
				return p, reqctx.Invalid("invalid " + name + ": " + err.Error())
			}
			continue
		}
		if name == "steps" {
			var steps *mcpapi.StepsIn
			if err := json.Unmarshal(raw, &steps); err != nil {
				return p, reqctx.Invalid("invalid steps: " + err.Error())
			}
			p.SetSteps, p.Steps = true, steps.Store()
			continue
		}
		if string(bytes.TrimSpace(raw)) == "null" {
			return p, reqctx.Invalid(name + " cannot be null")
		}
		var dst any
		switch name {
		case "subject":
			p.Subject = new(string)
			dst = p.Subject
		case "summary":
			p.Summary = new(string)
			dst = p.Summary
		case "type":
			p.Type = new(string)
			dst = p.Type
		case "ac":
			p.AC = new([]string)
			dst = p.AC
		case "dependsOn":
			p.DependsOn = new([]string)
			dst = p.DependsOn
		case "routine":
			p.Routine = new(bool)
			dst = p.Routine
		default:
			return p, reqctx.Invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return p, reqctx.Invalid("invalid " + name + ": " + err.Error())
		}
	}
	return p, nil
}

func (a *api) ancestors(c *gin.Context) {
	cards, err := a.st.Ancestors(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) tree(c *gin.Context) {
	node, err := a.st.Tree(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, node, err)
}

// fileTrees files card trees beneath :key, all or none; queue, false unless the person asks,
// queues the filed cards too. Each root takes card_file_tree's fields, so a proposal's JSON
// goes in as it is.
func (a *api) fileTrees(c *gin.Context) {
	var in struct {
		Roots []mcpapi.TreeIn `json:"roots"`
		Queue bool            `json:"queue"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	parent, err := a.st.GetCard(ctx, c.Param("key"))
	if err != nil {
		a.fail(c, err)
		return
	}
	roots := make([]core.NewTree, 0, len(in.Roots))
	for _, r := range in.Roots {
		roots = append(roots, r.Store())
	}
	nodes, err := a.st.FileTrees(ctx, parent.Repo, &parent.Key, roots, in.Queue, reqctx.Actor(c))
	respond(a, c, http.StatusCreated, gin.H{"roots": nodes}, err)
}

func (a *api) move(c *gin.Context) {
	var in struct {
		Before string `json:"before"`
		After  string `json:"after"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	moved, err := a.st.MoveCard(c.Request.Context(), c.Param("key"), core.Target{Before: in.Before, After: in.After}, reqctx.Actor(c))
	respond(a, c, http.StatusOK, moved.Cards, err)
}

// convert changes a card's type and reshapes the cards beneath it, or with dryRun only reports
// the changes it would make.
func (a *api) convert(c *gin.Context) {
	var in core.Convert
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	conv, err := a.st.ConvertCard(c.Request.Context(), c.Param("key"), in, reqctx.Actor(c))
	respond(a, c, http.StatusOK, conv, err)
}

type textBody struct {
	Text string `json:"text"`
}

func (a *api) comment(c *gin.Context) {
	var in textBody
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.Comment(c.Request.Context(), c.Param("key"), in.Text, reqctx.Actor(c))
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) closeCard(c *gin.Context) {
	var in textBody
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.mc.CloseCard(c.Request.Context(), c.Param("key"), in.Text, reqctx.Actor(c))
	respond(a, c, http.StatusOK, card, err)
}

// closeMergedText is the close comment of a bulk close sent without one.
const closeMergedText = "Closed with every merged card from the board"

func (a *api) closeMerged(c *gin.Context) {
	var in textBody
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		in.Text = closeMergedText
	}
	cards, err := a.st.CloseMerged(c.Request.Context(), c.Param("hash"), in.Text, reqctx.Actor(c))
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) unblock(c *gin.Context) {
	var in struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	if in.To == "closed" && a.blocked(ctx, c.Param("key")) {
		// a base whose trailer has landed closes without blocking the cards stacked on it
		if closed, ok, err := a.mc.CloseLanded(ctx, c.Param("key"), in.Text, reqctx.Actor(c)); ok {
			respond(a, c, http.StatusOK, closed.Card, err)
			return
		}
	}
	if in.To == "verifying" {
		ctx = a.mc.ReadBase(ctx, c.Param("key"), "blocked")
	}
	card, err := a.st.Unblock(ctx, c.Param("key"), in.To, in.Text, reqctx.Actor(c))
	respond(a, c, http.StatusOK, card, err)
}

// blocked reports whether key is a blocked card.
func (a *api) blocked(ctx context.Context, key string) bool {
	card, err := a.st.GetCard(ctx, key)
	return err == nil && card.Status == "blocked"
}

func (a *api) queue(c *gin.Context) {
	a.queueWith(c, a.st.QueueCard)
}

func (a *api) unqueue(c *gin.Context) {
	a.queueWith(c, a.st.UnqueueCard)
}

func (a *api) queueWith(c *gin.Context, fn func(context.Context, string, string, core.Actor) ([]core.Card, error)) {
	var in textBody
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	by := reqctx.Actor(c)
	if t := a.caller(c).Token; t != nil {
		// an agent token's queue is an agent's, never a person's go-ahead (card_wait's queued_by
		// human leaves it out); the store records its member beside it
		by = core.Actor{Kind: "agent", Name: t.Name}
	}
	cards, err := fn(c.Request.Context(), c.Param("key"), in.Text, by)
	respond(a, c, http.StatusOK, cards, err)
}
