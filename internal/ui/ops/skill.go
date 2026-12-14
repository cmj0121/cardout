// The agent skill files and their install indexes, served under /skill.

package ops

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/skill"
)

const markdownType = "text/markdown; charset=utf-8"

// RegisterSkill serves the agent install indexes and each agent's skill files under /skill:
// /skill/ the root index, /skill/<agent>/ that agent's index, /skill/<agent>/<file> its files, and
// /skill/cardout/<file> the default agent's files, as before skills were served per agent.
// The origin is serviceOrigin in service mode, otherwise the request Host, which the host guard has
// already checked. With bearer (service mode with a static token) its commands send the bearer header.
func RegisterSkill(r *gin.Engine, logger zerolog.Logger, serviceOrigin string, bearer bool) {
	index := func(c *gin.Context, render func(origin string, bearer bool) ([]byte, error)) {
		origin := serviceOrigin
		if origin == "" {
			origin = "http://" + c.Request.Host
		}
		out, err := render(origin, bearer)
		if err != nil {
			reqctx.Log(c.Request.Context(), &logger).Error().Err(err).Msg("render skill index")
			reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, markdownType, out)
	}
	notFound := func(c *gin.Context) {
		reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "not found")
	}

	r.GET("/skill", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/skill/")
	})
	r.GET("/skill/", func(c *gin.Context) { index(c, skill.Index) })
	r.GET("/skill/:agent/*file", func(c *gin.Context) {
		dir := c.Param("agent")
		name := strings.TrimPrefix(c.Param("file"), "/")
		a, ok := skill.Lookup(dir)
		if dir == skill.LegacyDir {
			a, ok = skill.Default(), name != ""
		}
		if !ok || dir == "" {
			notFound(c)
			return
		}
		switch name {
		case "":
			index(c, a.Index)
		case skill.VersionFile:
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, textType, []byte(a.Version()+"\n"))
		default:
			data, err := fs.ReadFile(a.Files(), name)
			if err != nil {
				notFound(c)
				return
			}
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, markdownType, data)
		}
	})
}
