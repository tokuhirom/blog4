package public

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal"
)

func SetupPublicRoutes(r *gin.Engine, queries *publicdb.Queries, cfg *internal.Config) {
	r.GET("/", func(c *gin.Context) {
		RenderTopPage(c, queries)
	})
	r.GET("/feed", func(c *gin.Context) {
		RenderFeed(c, queries, cfg)
	})
	// index.rss was the feed path in the old system; redirect readers to the new one.
	r.GET("/index.rss", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/feed")
	})
	r.GET("/entry/*filepath", func(c *gin.Context) {
		RenderEntryPage(c, queries, cfg)
	})
	r.GET("/search", func(c *gin.Context) {
		RenderSearchPage(c)
	})
	r.GET("/search-index.json", func(c *gin.Context) {
		RenderSearchIndex(c, queries)
	})
	r.StaticFile("/static/main.css", "public/static/main.css")
	r.StaticFile("/static/search.js", "public/static/search.js")
	r.StaticFile("/build-info.json", "build-info.json")
}
