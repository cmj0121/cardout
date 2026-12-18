// Exporting a workspace to a board file and importing one back.

package httpapi

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// exportWorkspace answers the request's workspace as a cardout-board file to download, to its
// owners and admins alone; an agent token never exports. Each export is in its audit log.
func (a *api) exportWorkspace(c *gin.Context) {
	id, _, ok := a.managedWorkspace(c, "export")
	if !ok {
		return
	}
	board, err := a.st.ExportWorkspace(c.Request.Context(), id)
	if err != nil {
		a.fail(c, err)
		return
	}
	var buf bytes.Buffer
	if err := core.WriteBoard(&buf, board); err != nil {
		a.fail(c, err)
		return
	}
	date, _, _ := strings.Cut(board.ExportedAt, "T")
	name := "cardout-" + cmp.Or(c.Param("slug"), "default") + "-" + date + ".json"
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/json; charset=utf-8", buf.Bytes())
}

// maxImportBody is the largest board file the API imports; a larger one goes through the
// server's own `cardout import`.
const maxImportBody = 50 << 20

const importTooLarge = "the import file is over 50 MiB; import it on the server with `cardout import` instead"

// tooLarge is a body already known to be over maxImportBody, from its Content-Length.
type tooLarge struct{}

func (tooLarge) Read([]byte) (int, error) { return 0, &http.MaxBytesError{Limit: maxImportBody} }

// importWorkspace imports the request's body, a cardout-board file, into the request's workspace,
// to its owners and admins alone; an agent token never imports. The query's dry_run answers the
// preview only, on_conflict=replace with confirm=<slug> replaces repositories already there.
func (a *api) importWorkspace(c *gin.Context) {
	id, _, ok := a.managedWorkspace(c, "import")
	if !ok {
		return
	}
	opt := core.WorkspaceImport{OnConflict: c.Query("on_conflict"), Confirm: c.Query("confirm"), Pending: a.review.Needs(c)}
	if v := c.Query("dry_run"); v != "" {
		dry, err := strconv.ParseBool(v)
		if err != nil {
			a.fail(c, reqctx.Invalid("dry_run must be true or false"))
			return
		}
		opt.DryRun = dry
	}
	var body io.Reader = http.MaxBytesReader(c.Writer, c.Request.Body, maxImportBody)
	if c.Request.ContentLength > maxImportBody {
		body = tooLarge{}
	}
	p, err := a.st.ImportWorkspace(c.Request.Context(), id, body, opt)
	if _, big := errors.AsType[*http.MaxBytesError](err); big {
		reqctx.ErrorJSON(c, http.StatusRequestEntityTooLarge, "too_large", importTooLarge)
		return
	}
	if err == nil && !p.DryRun {
		a.alertImport(c, p)
	}
	respond(a, c, http.StatusOK, p, err)
}

// alertImport tells the CardOut admins of the repositories import p made wait for review, the
// replaced ones included, and of the others it added.
func (a *api) alertImport(c *gin.Context, p core.ImportPreview) {
	var names, urls []string
	for _, r := range p.Added {
		if !r.ReviewRequested {
			names = append(names, cmp.Or(r.Name, r.Hash))
		}
	}
	for _, r := range slices.Concat(p.Added, p.Replaced) {
		if r.ReviewRequested {
			urls = append(urls, core.Deref(r.URL))
		}
	}
	a.alertRepos(c, names, urls)
}
