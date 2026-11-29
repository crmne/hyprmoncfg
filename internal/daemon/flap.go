package daemon

import (
	"time"

	"github.com/crmne/hyprmoncfg/internal/hypr"
)

// displayFlapWindow bounds how long a connector's link drop still explains it
// coming back lit while the displays sleep. A monitor that drops its link when
// DPMS puts it in standby, or scans its other inputs when the source goes
// quiet, returns within a second or two.
const displayFlapWindow = 15 * time.Second

// linkFlaps remembers connectors that dropped their link shortly before or
// while the displays slept. Hyprland starts a re-added output with DPMS on, so
// such an output comes back lit although nobody asked for light. Treating that
// as a wake reconciles a profile onto the lock screen, and the lock blanks the
// display again, which drops its link again: a loop that lights the lock screen
// every few seconds.
type linkFlaps struct {
	removedAt map[string]time.Time
}

func newLinkFlaps() *linkFlaps {
	return &linkFlaps{removedAt: make(map[string]time.Time)}
}

// Removed records a connector whose link dropped at now. Drops are recorded
// whatever the sleep state, because a display can drop before a poll has seen
// the others go dark; only a relight while the displays sleep reads them.
func (f *linkFlaps) Removed(name string, now time.Time) {
	if name == "" {
		return
	}
	f.removedAt[name] = now
}

// RelitDuringSleep returns the relit connectors when every lit, enabled output
// is one that dropped its link within the flap window. An output lit without
// having dropped is a real wake, the user asking for light or a newly
// connected display, and makes this report false.
func (f *linkFlaps) RelitDuringSleep(monitors []hypr.Monitor, now time.Time) ([]string, bool) {
	var relit []string
	for _, monitor := range monitors {
		if monitor.Disabled || !monitor.DPMSStatus {
			continue
		}
		droppedAt, ok := f.removedAt[monitor.Name]
		if !ok || now.Sub(droppedAt) > displayFlapWindow {
			return nil, false
		}
		relit = append(relit, monitor.Name)
	}
	return relit, len(relit) > 0
}

// Consume forgets the drops behind one explained relight, so they cannot
// explain another. The next relight needs a fresh drop to stay dark.
func (f *linkFlaps) Consume(names []string) {
	for _, name := range names {
		delete(f.removedAt, name)
	}
}

// Reset forgets every drop: the displays woke for real, or the machine
// suspended or resumed.
func (f *linkFlaps) Reset() {
	clear(f.removedAt)
}
