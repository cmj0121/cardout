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
// The origin is serviceOrigin in service mode, otherwise the request Host, which hostGuard has
// already checked. With bearer (service mode with a static token) its commands send the bearer header.
func registerSkill(r *gin.Engine, logger zerolog.Logger, serviceOrigin string, bearer bool) {
	files := skill.Files()
	r.GET("/skill", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/skill/")
	})
	r.GET("/skill/", func(c *gin.Context) {
		origin := serviceOrigin
		if origin == "" {
			origin = "http://" + c.Request.Host
		}
		out, err := skill.Index(origin, bearer)
		if err != nil {
			reqLog(c.Request.Context(), &logger).Error().Err(err).Msg("render skill index")
			errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, markdownType, out)
	})
	r.GET("/skill/cardout/*file", func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("file"), "/")
		if name == skill.VersionFile {
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, textType, []byte(skill.Version()+"\n"))
			return
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			errorJSON(c, http.StatusNotFound, string(store.NotFound), "not found")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, markdownType, data)
	})
}
