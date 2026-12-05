package router

import (
	"github.com/ai-go-hub/ai-go-admin/internal/kit/httpx"
	"github.com/ai-go-hub/ai-go-admin/internal/router/registry"
	"github.com/ai-go-hub/ai-go-admin/pkg/util"

	"github.com/gin-gonic/gin"
)

func init() {
	registry.Register(func(r *gin.Engine) {
		r.GET("/ping", func(c *gin.Context) {
			httpx.Success(c, httpx.WithData(gin.H{"boot_at": util.BootAt()}))
		})
	})
}
