package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMarketRelayWatcherReadRetry(t *testing.T) {
	const header = "price,bid,jumps\n"
	readErr := errors.New("injected read failure")
	for _, tc := range []struct {
		name, row, interruptedRow, status string
		retry                             bool
	}{
		{"reader error", "100,True,0\n", "", "read market export row 2: injected read failure", true},
		{"interrupted CRLF", "100,True,\"0\"\r\n", "100,True,\"0\"\r", "read market export row 2: injected read failure", true},
		{"buffered reader error", "100,True,0\n", "100,True,0\n", "read market export row 2: injected read failure", true},
		{"malformed CSV", "\"100,True,0\n", "", "extraneous or missing \" in quoted-field", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "export.txt")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan tea.Msg, 10)
			var attempts []error
			process := marketRelayFileProcessor(ctx, newMarketRelayRuntime(relayTestConfig()), false, events, func(r io.Reader) ([]Order, error) {
				if tc.retry && len(attempts) == 0 {
					row := iotest.DataErrReader(io.MultiReader(
						io.LimitReader(r, int64(len(tc.interruptedRow))),
						iotest.ErrReader(readErr),
					))
					r = io.MultiReader(io.LimitReader(r, int64(len(header))), row)
				}
				return ParseMarketCSV(r)
			})
			ticks := make(chan time.Time, 5)
			for range cap(ticks) {
				ticks <- time.Time{}
			}
			var stable fileSignature
			scans := 0
			err := watchDirectoryScansWithSignature(ctx, dir, func(gotPath string, signature fileSignature) error {
				if gotPath != path || signature != stable || scans != 3+len(attempts) {
					t.Fatalf("unexpected attempt on scan %d: %s (%+v)", scans, gotPath, signature)
				}
				err := process(gotPath, &signature)
				attempts = append(attempts, err)
				return err
			}, func(dir string) (map[string]fileSignature, error) {
				scans++
				files, err := scanDirectory(dir)
				if scans == 2 {
					stable = files[path]
				} else if scans > 2 && files[path] != stable {
					t.Fatalf("signature changed on scan %d: %+v", scans, files[path])
				}
				if scans == 6 {
					cancel()
				}
				return files, err
			}, ticks, func() {
				if err := os.WriteFile(path, []byte(header+tc.row), 0o600); err != nil {
					t.Fatal(err)
				}
			}, true)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("watcher error = %v", err)
			}

			wantSnapshots := 0
			if tc.retry {
				wantSnapshots = 1
				if len(attempts) != 2 || !errors.Is(attempts[0], errRetryFile) || !errors.Is(attempts[0], readErr) || attempts[1] != nil {
					t.Errorf("attempts = %v, want reader error flagged for retry, then success", attempts)
				}
			} else if len(attempts) != 1 || !errors.Is(attempts[0], errConsumedFile) {
				t.Errorf("attempts = %v, want a single consumed error", attempts)
			}
			var snapshots, failures int
			for len(events) > 0 {
				event := (<-events).(marketRelayEvent)
				if event.isError {
					failures++
					if !strings.Contains(event.status, tc.status) || strings.Contains(event.status, "retrying") != tc.retry {
						t.Errorf("unexpected error status: %q", event.status)
					}
				}
				if event.snapshot != nil {
					snapshots++
					if event.snapshot.item != "export" || len(event.orders) != 1 || event.orders[0].PriceCents != 10_000 {
						t.Errorf("unexpected snapshot: %+v, orders: %+v", event.snapshot, event.orders)
					}
				}
			}
			if failures != 1 || snapshots != wantSnapshots {
				t.Errorf("published %d failures and %d snapshots, want 1 failure and %d snapshots", failures, snapshots, wantSnapshots)
			}
		})
	}
}
