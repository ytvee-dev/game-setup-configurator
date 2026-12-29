package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/whitewind"
)

func main() {
	var config whitewind.Config
	flag.StringVar(&config.APIURL, "api-url", "", "источник служебного API GSC")
	flag.StringVar(&config.WorkerID, "worker-id", "", "постоянный идентификатор сборщика")
	manifestPath := flag.String("manifest", "", "путь к JSON с разделами БВ и сопоставлением городов")
	flag.Parse()
	if *manifestPath == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	config.Token = os.Getenv("GSC_SERVICE_TOKEN")
	manifest, err := readManifest(*manifestPath)
	if err != nil {
		log.Fatal(err)
	}
	config.Manifest = manifest
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	state, err := whitewind.Run(ctx, config)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(state)
}

func readManifest(path string) (whitewind.Manifest, error) {
	file, err := os.Open(path)
	if err != nil {
		return whitewind.Manifest{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var manifest whitewind.Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return whitewind.Manifest{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return whitewind.Manifest{}, errors.New("манифест должен содержать один объект JSON")
	}
	return manifest, nil
}
