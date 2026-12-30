package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/core"
	"github.com/spf13/cobra"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
)

const (
	dailyJob   = "gsc-catalog-whitewind"
	prepareJob = "gsc-catalog-prepare"
)

type config struct {
	publish.Policy
	DailyCron   string `json:"dailyCron"`
	PrepareCron string `json:"prepareCron"`
}

func readConfig(path string) (config, error) {
	file, err := os.Open(path)
	if err != nil {
		return config{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var settings config
	if err := decoder.Decode(&settings); err != nil {
		return config{}, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return config{}, errors.New("catalog configuration must contain one JSON object")
	}
	if settings.DailyCron == "" {
		settings.DailyCron = "0 2 * * *"
	}
	if settings.PrepareCron == "" {
		settings.PrepareCron = "*/5 * * * *"
	}
	return settings, settings.Policy.Validate()
}

// Register wires scheduled processing to serve and adds a local rollback
// command. The public catalog HTTP handler never starts either operation.
func Register(server *pocketbase.PocketBase, path string, verify publish.MissingVerifier) {
	server.RootCmd.AddCommand(&cobra.Command{
		Use:   "catalog-estimate-stage EXPECTED_VERSION AUDIT_RUN",
		Short: "Prepare a price-only estimate version for operator review",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := publish.StageEstimateRefresh(server, args[0], args[1], time.Now())
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), version)
			return err
		},
	}, &cobra.Command{
		Use:   "catalog-estimate-activate VERSION",
		Short: "Activate a reviewed price-only estimate version",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return publish.ActivateEstimateRefresh(server, args[0], time.Now())
		},
	})
	server.RootCmd.AddCommand(&cobra.Command{
		Use:   "catalog-rollback EXPECTED_VERSION",
		Short: "Restore the catalog snapshot preceding EXPECTED_VERSION",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := publish.Rollback(server, args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), version)
			return err
		},
	})

	if path == "" {
		return
	}
	server.OnServe().BindFunc(func(event *core.ServeEvent) error {
		settings, err := readConfig(path)
		if err == nil {
			err = registerCron(event.App, settings, verify)
		}
		if err != nil {
			event.App.Logger().Error("Catalog scheduling disabled", "error", err)
		}
		return event.Next()
	})
}

func registerCron(app core.App, settings config, verify publish.MissingVerifier) error {
	if verify == nil {
		return errors.New("catalog requires the manufacturer evidence verifier")
	}
	scheduler := app.Cron()
	var daily, progress sync.Mutex
	if err := scheduler.Add(dailyJob, settings.DailyCron, func() {
		if !daily.TryLock() {
			return
		}
		defer daily.Unlock()
		if err := QueueDaily(app, settings.Policy, time.Now()); err != nil {
			app.Logger().Error("Queue daily catalog import", "error", err)
		}
	}); err != nil {
		return err
	}

	err := scheduler.Add(prepareJob, settings.PrepareCron, func() {
		if !progress.TryLock() {
			return
		}
		defer progress.Unlock()
		version, err := Prepare(app, settings.Policy, time.Now(), verify)
		if err == nil && version != "" {
			err = publish.Activate(app, version)
		}
		if err != nil {
			app.Logger().Error("Prepare catalog publication", "error", err)
		}
	})
	if err != nil {
		scheduler.Remove(dailyJob)
	}
	return err
}
