package main

import (
	"context"
	"testing"
	"time"

	"github.com/hzhan516/medmemo/pkg/models"
)

func TestSweepExpiredData_ExpiresDatabaseCopiesWithTheRecycleBinPeriod(t *testing.T) {
	var cutoff time.Time
	app := &WailsApp{
		config:       &models.AppConfig{MemoryTrashDays: 7},
		purgeBackups: func(before time.Time) error { cutoff = before; return nil },
	}

	app.sweepExpiredData(context.Background())

	if age := time.Since(cutoff); age < 7*24*time.Hour-time.Hour || age > 7*24*time.Hour+time.Hour {
		t.Fatalf("expected a cutoff 7 days ago, got %v old", age)
	}
}
