package app

import (
	"net/http"
	"os"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/plugins/migratecmd"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/httpapi/catalog"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/httpapi/configurator"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/httpapi/feedback"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
	catalogjobs "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/jobs/catalog"
	_ "github.com/ytvee-dev/gaming-setup-configurator-backend/migrations/catalog"
)

func New(dataDir, serviceToken string) *pocketbase.PocketBase {
	return NewWithCatalog(dataDir, serviceToken, nil)
}

func NewWithCatalog(dataDir, serviceToken string, verify publish.MissingVerifier) *pocketbase.PocketBase {
	server := pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: dataDir})
	migratecmd.MustRegister(server, server.RootCmd, migratecmd.Config{})
	catalogjobs.Register(server, os.Getenv("GSC_CATALOG_CONFIG"), verify)
	server.OnServe().BindFunc(func(event *core.ServeEvent) error {
		// Operators create the first superuser through the local CLI.
		event.InstallerFunc = nil

		pilot := event.Router.Group("/api/pilot")
		pilot.GET("/catalog", catalog.Get)
		manual := configurator.Handler{Check: service.PilotChecks}
		pilot.POST("/configurator", manual.Configure)
		pilot.POST("/preview", manual.Preview)
		pilot.POST("/chat", configurator.Chat(server.DataDir()))
		pilot.POST("/feedback", feedback.Post).Unbind(apis.DefaultActivityLoggerMiddlewareId)

		service := event.Router.Group("/api/internal")
		service.BindFunc(requireServiceToken(serviceToken))
		service.POST("/claimJob", protocol.ClaimJob)
		service.POST("/acceptBatch", protocol.AcceptBatch)
		service.POST("/finishJob", protocol.FinishJob)
		service.POST("/stageRetailerAudit", protocol.StageRetailerAudit)
		service.GET("/health", func(event *core.RequestEvent) error {
			return event.NoContent(http.StatusNoContent)
		})

		operator := event.Router.Group("/api/internal/catalog-operator")
		operator.Bind(apis.RequireSuperuserAuth())
		operator.POST("/estimate", estimateOperation)
		return event.Next()
	})
	return server
}
