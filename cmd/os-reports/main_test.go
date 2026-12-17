package main

import (
	"context"
	"errors"
	"testing"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfigPrefersTheReaderDSN(t *testing.T) {
	c, err := loadConfig(envOf(map[string]string{"ANALYTICS_READER_DATABASE_URL": "postgres://reader", "ANALYTICS_DATABASE_URL": "postgres://writer"}))
	if err != nil || c.analyticsURL != "postgres://reader" || c.httpAddr != ":8092" {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestLoadConfigFallsBackToTheProjectorDSN(t *testing.T) {
	c, err := loadConfig(envOf(map[string]string{"ANALYTICS_DATABASE_URL": "postgres://writer", "HTTP_ADDR": ":9"}))
	if err != nil || c.analyticsURL != "postgres://writer" || c.httpAddr != ":9" {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestLoadConfigRefusesWithoutADSN(t *testing.T) {
	if _, err := loadConfig(envOf(map[string]string{})); !errors.Is(err, errMissingAnalyticsURL) {
		t.Fatalf("err = %v", err)
	}
	if err := run(context.Background(), envOf(map[string]string{})); !errors.Is(err, errMissingAnalyticsURL) {
		t.Fatalf("run must refuse before opening anything: %v", err)
	}
}

func TestLoadConfigParsesTheInRegionTargets(t *testing.T) {
	c, err := loadConfig(envOf(map[string]string{"ANALYTICS_DATABASE_URL": "postgres://w", "IN_REGION_TARGETS": "south=7500,north=9000", "IN_REGION_TARGET_DEFAULT_BPS": "6000"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.targets.ForRegion("south"); got == nil || *got != 0.75 {
		t.Fatalf("south = %v", got)
	}
	if got := c.targets.ForRegion("east"); got == nil || *got != 0.6 {
		t.Fatalf("default = %v", got)
	}
}

// Opt-in: no setting means no target line (today's behaviour).
func TestLoadConfigWithoutTargetsDrawsNoLine(t *testing.T) {
	c, err := loadConfig(envOf(map[string]string{"ANALYTICS_DATABASE_URL": "postgres://w"}))
	if err != nil || c.targets.ForRegion("south") != nil || c.targets.ForNetwork() != nil {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestMalformedTargetsRefuseToStart(t *testing.T) {
	for _, env := range []map[string]string{
		{"IN_REGION_TARGETS": "south"},
		{"IN_REGION_TARGETS": "south=abc"},
		{"IN_REGION_TARGET_DEFAULT_BPS": "20000"},
	} {
		env["ANALYTICS_DATABASE_URL"] = "postgres://w"
		if _, err := loadConfig(envOf(env)); !errors.Is(err, report.ErrInvalidTargets) {
			t.Errorf("%v: err = %v, want ErrInvalidTargets", env, err)
		}
		if err := run(context.Background(), envOf(env)); !errors.Is(err, report.ErrInvalidTargets) {
			t.Errorf("%v: run must refuse before opening anything: %v", env, err)
		}
	}
}
