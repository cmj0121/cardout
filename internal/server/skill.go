package server

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/skill"
)

const markdownType = "text/markdown; charset=utf-8"

// registerSkill serves the agent install index and the skill files under /skill.
// The origin is the request Host, which hostGuard has already checked.
func registerSkill(r *gin.Engine, logger zerolog.Logger) {
	files := skill.Files()
	r.GET("/skill", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/skill/")
	})
	r.GET("/skill/", func(c *gin.Context) {
		out, err := skill.Index("http://" + c.Request.Host)
		if err != nil {
			logger.Error().Err(err).Msg("render skill index")
			errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, markdownType, out)
	})
	r.GET("/skill/cardout/*file", func(c *gin.Context) {
		data, err := fs.ReadFile(files, strings.TrimPrefix(c.Param("file"), "/"))
		if err != nil {
			errorJSON(c, http.StatusNotFound, string(store.NotFound), "not found")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, markdownType, data)
	})
}
