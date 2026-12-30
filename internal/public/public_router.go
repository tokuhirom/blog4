package public

import (
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal"
)

func SetupPublicRoutes(r *gin.Engine, db *sql.DB, queries *publicdb.Queries, cfg *internal.Config) {
	r.GET("/", func(c *gin.Context) {
		RenderTopPage(c, queries, cfg, langJapanese)
	})
	r.GET("/en/", func(c *gin.Context) {
		RenderTopPage(c, queries, cfg, langEnglish)
	})
	r.GET("/feed", func(c *gin.Context) {
		RenderFeed(c, queries, cfg)
	})
	// index.rss was the feed path in the old system; redirect readers to the new one.
	r.GET("/index.rss", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/feed")
	})
	r.GET("/entry/*filepath", func(c *gin.Context) {
		RenderEntryPage(c, queries, cfg, langJapanese)
	})
	r.GET("/en/entry/*filepath", func(c *gin.Context) {
		RenderEntryPage(c, queries, cfg, langEnglish)
	})
	r.GET("/search", func(c *gin.Context) {
		RenderSearchPage(c, db, queries)
	})
	r.StaticFile("/static/main.css", "public/static/main.css")
	r.StaticFile("/static/search.js", "public/static/search.js")
	r.StaticFile("/build-info.json", "build-info.json")
}
