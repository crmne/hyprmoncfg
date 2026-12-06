package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmne/hyprmoncfg/internal/appstatus"
	"github.com/crmne/hyprmoncfg/internal/config"
	"github.com/crmne/hyprmoncfg/internal/profile"
)

func TestConfirmApplySignalRejectsConfiguration(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	signals := make(chan os.Signal, 1)
	signals <- os.Interrupt
	var output bytes.Buffer

	keep, err := confirmApplyWithInput(10, reader, &output, signals)
	if err != nil {
		t.Fatalf("confirm after signal: %v", err)
	}
	if keep {
		t.Fatal("expected signal to reject unconfirmed configuration")
	}
}

func TestDoctorReportsMissingGeneratedMonitorConfig(t *testing.T) {
	dir := t.TempDir()
	rootPath := filepath.Join(dir, "hyprland.lua")
	monitorsPath := filepath.Join(dir, "hyprmoncfg-monitors.lua")
	if err := os.WriteFile(rootPath, []byte(config.IncludeLine(config.HyprConfigLua, monitorsPath)+"\n"), 0o644); err != nil {
		t.Fatalf("write root config: %v", err)
	}

	cmd := newDoctorCmd(&monitorsPath, &rootPath)
	var output bytes.Buffer
	cmd.SetOut(&output)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("doctor: %v", err)
	}

	got := output.String()
	if !strings.Contains(got, "PROBLEM") || !strings.Contains(got, "does not exist") {
		t.Fatalf("doctor output did not report the missing generated file:\n%s", got)
	}
}

func TestRotationSummarySaysHowPanelsTurn(t *testing.T) {
	for _, tc := range []struct {
		rotation appstatus.Rotation
		want     string
	}{
		{appstatus.Rotation{}, "Automatic rotation: no orientation sensor"},
		{appstatus.Rotation{SensorClaimPending: true}, "Automatic rotation: waiting for access to the orientation sensor"},
		{appstatus.Rotation{Available: true, Quarters: 1}, "Automatic rotation: following the sensor, turned 90°"},
		{appstatus.Rotation{Available: true, Locked: true, Quarters: 2}, "Automatic rotation: locked, upside down"},
		{appstatus.Rotation{Available: true, Paused: true}, "Automatic rotation: paused while folded as a laptop, upright"},
		{appstatus.Rotation{Available: true, Quarters: 3, Reversed: true}, "Automatic rotation: following the sensor, turned 270°, direction reversed"},
	} {
		if got := rotationSummary(tc.rotation); got != tc.want {
			t.Errorf("rotationSummary(%+v) = %q, want %q", tc.rotation, got, tc.want)
		}
	}
}

func TestRotationRejectsUnknownActions(t *testing.T) {
	for args, want := range map[string]string{
		"spin":             "unknown rotation action",
		"direction":        "direction is normal or reversed",
		"direction upside": "direction is normal or reversed",
		"lock now":         "lock takes no value",
		"calibrate now":    "calibrate takes no value",
	} {
		cmd := newRotationCmd()
		cmd.SetArgs(strings.Fields(args))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err = %v, want %q", args, err, want)
		}
	}
}

func TestRenameCommandWithoutADaemon(t *testing.T) {
	// An empty runtime directory has no daemon socket, so this stays in direct
	// mode and never reaches a running hyprmoncfgd.
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	// The command needs hyprctl to exist, not to do anything.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hyprctl"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	configDir := t.TempDir()
	store := profile.NewStore(configDir)
	p := profile.New("Dock", []profile.OutputConfig{{Key: "a", Name: "DP-1", Enabled: true, Width: 1920, Height: 1080, Refresh: 60, Scale: 1}})
	if err := store.Save(p); err != nil {
		t.Fatal(err)
	}
	cmd := newRenameCmd(&configDir)
	var output strings.Builder
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"Dock", "Studio"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(output.String()); got != `Renamed profile "Dock" to "Studio"` {
		t.Fatalf("output %q", got)
	}
	if _, err := store.Load("Studio"); err != nil {
		t.Fatal(err)
	}
}

func TestApplyRefusesWithoutTerminalBeforeChangingAnything(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "never-created")
	monitorsConf, hyprConfig := "", ""
	cmd := newApplyCmd(&configDir, &monitorsConf, &hyprConfig)
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"Desk"})

	err := cmd.Execute()
	if !errors.Is(err, errConfirmNeedsTerminal) {
		t.Fatalf("apply without a terminal: got %v, want %v", err, errConfirmNeedsTerminal)
	}
	if !strings.Contains(err.Error(), "--confirm-timeout 0") {
		t.Fatalf("error should name the flag that skips confirmation: %v", err)
	}
	if _, statErr := os.Stat(configDir); !os.IsNotExist(statErr) {
		t.Fatalf("apply touched the config directory before refusing: %v", statErr)
	}
}

func TestRequireConfirmTerminal(t *testing.T) {
	saved := isTerminal
	defer func() { isTerminal = saved }()

	for _, tc := range []struct {
		name     string
		timeout  int
		terminal bool
		wantErr  bool
	}{
		{"terminal with confirmation", 30, true, false},
		{"no terminal with confirmation", 30, false, true},
		{"no terminal without confirmation", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isTerminal = func(io.Reader) bool { return tc.terminal }
			err := requireConfirmTerminal(tc.timeout, strings.NewReader(""))
			if (err != nil) != tc.wantErr {
				t.Fatalf("requireConfirmTerminal(%d) = %v, want error %v", tc.timeout, err, tc.wantErr)
			}
		})
	}
}
