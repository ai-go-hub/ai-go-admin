package admin

import (
	handlerPlugin "github.com/ai-go-hub/ai-go-admin/internal/handler/admin/plugin"
	"github.com/ai-go-hub/ai-go-admin/internal/router/registry"
	svcPlugin "github.com/ai-go-hub/ai-go-admin/internal/service/admin/plugin"

	"github.com/gin-gonic/gin"
)

func init() {
	registry.RegisterAdmin(func(group *gin.RouterGroup) {
		svc := svcPlugin.NewService()
		h := handlerPlugin.NewHandler(svc)

		subGroup := group.Group("/plugin")
		h.RegisterRoutes(subGroup)
	})
}
