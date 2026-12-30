package main

import (
	"flag"
	"log"
	"os"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/httpapi/feedback"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "feedback-maintenance" {
		flags := flag.NewFlagSet("feedback-maintenance", flag.ExitOnError)
		dataDir := flags.String("dir", "", "existing PocketBase data directory for isolation checks")
		_ = flags.Parse(os.Args[2:])
		if *dataDir == "" || flags.NArg() != 0 {
			log.Fatal("feedback-maintenance requires --dir")
		}
		if err := feedback.MaintainOffline(*dataDir); err != nil {
			log.Fatal("feedback maintenance failed")
		}
		return
	}

	server := app.NewWithCatalog("pb_data", os.Getenv("GSC_SERVICE_TOKEN"), manufacturers.VerifiedMissing)
	if err := server.Start(); err != nil {
		log.Fatal(err)
	}
}
