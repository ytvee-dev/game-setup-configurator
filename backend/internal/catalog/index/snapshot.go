package index

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

const (
	CollectionName = "catalog_entry_snapshots"
	PublishedID    = "activecatalog01"
)

var ErrNotPublished = errors.New("catalog has no published entry snapshot")

type City struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Snapshot struct {
	Version    string
	ObservedAt time.Time
	Cities     []City
}

func ReadPublished(app core.App) (Snapshot, error) {
	record, err := app.FindRecordById(CollectionName, PublishedID)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotPublished
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("read published catalog entry: %w", err)
	}

	snapshot := Snapshot{
		Version:    record.GetString("version"),
		ObservedAt: record.GetDateTime("observedAt").Time().UTC(),
	}
	if err := record.UnmarshalJSONField("cities", &snapshot.Cities); err != nil {
		return Snapshot{}, fmt.Errorf("decode published catalog cities: %w", err)
	}
	if strings.TrimSpace(snapshot.Version) == "" || snapshot.ObservedAt.IsZero() || len(snapshot.Cities) == 0 {
		return Snapshot{}, errors.New("published catalog entry is incomplete")
	}
	for _, city := range snapshot.Cities {
		if strings.TrimSpace(city.ID) == "" || strings.TrimSpace(city.Name) == "" {
			return Snapshot{}, errors.New("published catalog entry contains an incomplete city")
		}
	}
	return snapshot, nil
}
