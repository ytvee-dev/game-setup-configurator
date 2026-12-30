package app

import (
	"net/http"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
)

func estimateOperation(event *core.RequestEvent) error {
	var request struct {
		Action  string `json:"action"`
		Version string `json:"version"`
		Run     string `json:"run"`
		Digest  string `json:"digest"`
	}
	if err := event.BindBody(&request); err != nil || request.Version == "" {
		return event.BadRequestError("Invalid catalog operator request.", nil)
	}
	response := map[string]string{"version": request.Version}
	var err error
	switch request.Action {
	case "prepare":
		response["version"], err = publish.StageEstimateRefresh(event.App, request.Version, request.Run, time.Now())
	case "review":
		response["digest"], err = publish.ReviewEstimate(event.App, request.Version)
	case "activate":
		err = publish.ActivateReviewedEstimate(event.App, request.Version, request.Digest, time.Now())
	case "rollback":
		response["version"], err = publish.RollbackEstimate(event.App, request.Version)
	default:
		return event.BadRequestError("Unknown catalog operation.", nil)
	}
	if err != nil {
		event.App.Logger().Warn("Catalog operator operation rejected", "action", request.Action, "error", err)
		return event.JSON(http.StatusConflict, map[string]string{"message": "Catalog operation rejected."})
	}
	return event.JSON(http.StatusOK, response)
}
