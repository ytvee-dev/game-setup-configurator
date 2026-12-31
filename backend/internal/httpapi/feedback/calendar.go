package feedback

import (
	"encoding/json"
	"errors"
	"os"
	"time"
	_ "time/tzdata"
)

type calendar struct {
	From      string          `json:"from"`
	Through   string          `json:"through"`
	Overrides map[string]bool `json:"overrides"`
	zone      *time.Location
}

func readCalendar(path string) (calendar, error) {
	var c calendar
	if path == "" {
		return c, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	zone, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		return c, err
	}
	c.zone = zone
	valid := func(date string) bool { _, err := time.Parse(time.DateOnly, date); return err == nil }
	if !valid(c.From) || !valid(c.Through) || c.From > c.Through {
		return c, errors.New("invalid calendar coverage")
	}
	for date := range c.Overrides {
		if !valid(date) || date < c.From || date > c.Through {
			return c, errors.New("invalid calendar override")
		}
	}
	return c, nil
}

func (c calendar) due(created time.Time) *time.Time {
	if c.zone == nil {
		return nil
	}
	date := created.In(c.zone)
	if key := date.Format(time.DateOnly); key < c.From || key > c.Through {
		return nil
	}
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, c.zone)
	for remaining := 3; remaining > 0; {
		day = day.AddDate(0, 0, 1)
		key := day.Format(time.DateOnly)
		if key > c.Through {
			return nil
		}
		working, override := c.Overrides[key]
		if !override {
			working = day.Weekday() != time.Saturday && day.Weekday() != time.Sunday
		}
		if working {
			remaining--
		}
	}
	deadline := day.AddDate(0, 0, 1).UTC()
	return &deadline
}
