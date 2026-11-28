package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

const maxBody = 1 << 20

var actor = store.Actor{Kind: "human", Name: "local"}

type api struct {
	st     store.Store
	broker *Broker
	logger zerolog.Logger
}

func registerAPI(r *gin.Engine, logger zerolog.Logger, st store.Store, b *Broker) {
	a := &api{st: st, broker: b, logger: logger}
	v1 := r.Group("/api/v1")
	v1.GET("/repos", a.listRepos)
	v1.POST("/repos", a.createRepo)
	v1.GET("/repos/:hash/cards", a.listCards)
	v1.GET("/repos/:hash/counts", a.counts)
	v1.GET("/repos/:hash/rules", a.rules)
	v1.GET("/repos/:hash/events", a.events)
	v1.POST("/repos/:hash/cards", a.createCard)
	v1.GET("/cards/:key", a.getCard)
	v1.PATCH("/cards/:key", a.updateCard)
	v1.GET("/cards/:key/ancestors", a.ancestors)
	v1.GET("/cards/:key/tree", a.tree)
	v1.POST("/cards/:key/move", a.move)
	v1.POST("/cards/:key/comments", a.comment)
	v1.POST("/cards/:key/close", a.closeCard)
	v1.POST("/cards/:key/unblock", a.unblock)
}

func errorJSON(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

var codeStatus = map[store.Code]int{
	store.Invalid:   http.StatusBadRequest,
	store.CrossRepo: http.StatusBadRequest,
	store.NotFound:  http.StatusNotFound,
	store.Forbidden: http.StatusConflict,
	store.Conflict:  http.StatusConflict,
}

func (a *api) fail(c *gin.Context, err error) {
	if e, ok := errors.AsType[*store.Error](err); ok {
		if status, known := codeStatus[e.Code]; known {
			errorJSON(c, status, string(e.Code), e.Message)
			return
		}
	}
	a.logger.Error().Err(err).
		Str("method", c.Request.Method).
		Str("path", c.Request.URL.Path).
		Msg("request failed")
	errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
}

func invalid(message string) error {
	return &store.Error{Code: store.Invalid, Message: message}
}

// readBody returns the request body, limited to maxBody bytes.
func readBody(c *gin.Context) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, invalid("request body too large")
		}
		return nil, err
	}
	return b, nil
}

// decodeObject reads the body as one JSON object, rejecting trailing data.
func decodeObject(c *gin.Context) (map[string]json.RawMessage, error) {
	b, err := readBody(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return nil, invalid("invalid request body: expected a JSON object")
	}
	if dec.More() {
		return nil, invalid("invalid request body: trailing data")
	}
	return fields, nil
}

// bind decodes the body into the struct pointed to by v; every key must
// exactly match one of its json tags.
func bind(c *gin.Context, v any) error {
	fields, err := decodeObject(c)
	if err != nil {
		return err
	}
	allowed := map[string]reflect.StructField{}
	t := reflect.TypeOf(v).Elem()
	for i := range t.NumField() {
		f := t.Field(i)
		allowed[f.Tag.Get("json")] = f
	}
	rv := reflect.ValueOf(v).Elem()
	for name, raw := range fields {
		f, ok := allowed[name]
		if !ok {
			return invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, rv.FieldByIndex(f.Index).Addr().Interface()); err != nil {
			return invalid("invalid " + name + ": " + err.Error())
		}
	}
	return nil
}

func respond[T any](a *api, c *gin.Context, status int, v T, err error) {
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(status, v)
}

func (a *api) listRepos(c *gin.Context) {
	repos, err := a.st.ListRepos(c.Request.Context())
	respond(a, c, http.StatusOK, repos, err)
}

func (a *api) createRepo(c *gin.Context) {
	var in struct {
		Hash string `json:"hash"`
		Name string `json:"name"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	repo, err := a.st.CreateRepo(c.Request.Context(), store.NewRepo{Hash: in.Hash, Name: in.Name})
	respond(a, c, http.StatusCreated, repo, err)
}

func (a *api) listCards(c *gin.Context) {
	cards, err := a.st.ListCards(c.Request.Context(), store.CardFilter{
		Repo:   c.Param("hash"),
		Status: c.QueryArray("status"),
		Type:   c.QueryArray("type"),
	})
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) counts(c *gin.Context) {
	n, err := a.st.Counts(c.Request.Context(), c.Param("hash"))
	respond(a, c, http.StatusOK, n, err)
}

func (a *api) rules(c *gin.Context) {
	ctx := c.Request.Context()
	if _, err := findRepo(ctx, a.st, c.Param("hash")); err != nil {
		a.fail(c, err)
		return
	}
	r, err := a.st.GetRules(ctx, c.Param("hash"))
	respond(a, c, http.StatusOK, r, err)
}

func (a *api) createCard(c *gin.Context) {
	var in struct {
		Type    string   `json:"type"`
		Subject string   `json:"subject"`
		Summary string   `json:"summary"`
		AC      []string `json:"ac"`
		Parent  *string  `json:"parent"`
		Place   string   `json:"place"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.CreateCard(c.Request.Context(), store.NewCard{
		Repo:    c.Param("hash"),
		Type:    in.Type,
		Subject: in.Subject,
		Summary: in.Summary,
		AC:      in.AC,
		Parent:  in.Parent,
		Place:   in.Place,
	}, actor)
	respond(a, c, http.StatusCreated, card, err)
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
	card, err := a.st.UpdateCard(c.Request.Context(), c.Param("key"), p, actor)
	respond(a, c, http.StatusOK, card, err)
}

// clearable returns the value and Set flag of a patch field that null clears, or nils.
func clearable(p *store.CardPatch, name string) (**string, *bool) {
	switch name {
	case "parent":
		return &p.Parent, &p.SetParent
	case "branch":
		return &p.Branch, &p.SetBranch
	case "pr":
		return &p.PR, &p.SetPR
	}
	return nil, nil
}

// bindPatch decodes a PATCH body; only "parent", "branch" and "pr" may be null (null clears them).
func bindPatch(c *gin.Context) (store.CardPatch, error) {
	var p store.CardPatch
	fields, err := decodeObject(c)
	if err != nil {
		return p, err
	}
	for name, raw := range fields {
		if nullable, set := clearable(&p, name); set != nil {
			*set = true
			if err := json.Unmarshal(raw, nullable); err != nil {
				return p, invalid("invalid " + name + ": " + err.Error())
			}
			continue
		}
		if string(bytes.TrimSpace(raw)) == "null" {
			return p, invalid(name + " cannot be null")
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
		default:
			return p, invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return p, invalid("invalid " + name + ": " + err.Error())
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

func (a *api) move(c *gin.Context) {
	var in struct {
		Before string `json:"before"`
		After  string `json:"after"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	cards, err := a.st.MoveCard(c.Request.Context(), c.Param("key"), store.Target{Before: in.Before, After: in.After}, actor)
	respond(a, c, http.StatusOK, cards, err)
}

type textBody struct {
	Text string `json:"text"`
}

func (a *api) comment(c *gin.Context) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.Comment(c.Request.Context(), c.Param("key"), in.Text, actor)
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) closeCard(c *gin.Context) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.CloseCard(c.Request.Context(), c.Param("key"), in.Text, actor)
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) unblock(c *gin.Context) {
	var in struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.Unblock(c.Request.Context(), c.Param("key"), in.To, in.Text, actor)
	respond(a, c, http.StatusOK, card, err)
}
