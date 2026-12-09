package server

import (
	"bytes"
	"cmp"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/store"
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
	if err := store.WriteBoard(&buf, board); err != nil {
		a.fail(c, err)
		return
	}
	date, _, _ := strings.Cut(board.ExportedAt, "T")
	name := "cardout-" + cmp.Or(c.Param("slug"), "default") + "-" + date + ".json"
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/json; charset=utf-8", buf.Bytes())
}
