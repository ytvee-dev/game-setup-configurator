package main

import (
	"log"
	"os"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
)

func main() {
	server := app.NewWithCatalog("pb_data", os.Getenv("GSC_SERVICE_TOKEN"), manufacturers.VerifiedMissing)
	if err := server.Start(); err != nil {
		log.Fatal(err)
	}
}
