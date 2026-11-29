package daemon

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/crmne/hyprmoncfg/internal/hypr"
)

func TestLinkFlapsTreatsARelitDroppedOutputAsAFlap(t *testing.T) {
	now := time.Now()
	flaps := newLinkFlaps()
	flaps.Removed("HDMI-A-1", now.Add(-time.Second))

	relit, ok := flaps.RelitDuringSleep([]hypr.Monitor{
		{Name: "HDMI-A-1", DPMSStatus: true},
		{Name: "HDMI-A-2"},
		{Name: "DP-1", Disabled: true, DPMSStatus: true},
	}, now)
	if !ok || strings.Join(relit, ",") != "HDMI-A-1" {
		t.Fatalf("relit = %v, %t; want [HDMI-A-1], true", relit, ok)
	}
}

func TestLinkFlapsTreatsAnOutputLitWithoutADropAsAWake(t *testing.T) {
	now := time.Now()
	flaps := newLinkFlaps()
	flaps.Removed("HDMI-A-1", now.Add(-time.Second))

	if _, ok := flaps.RelitDuringSleep([]hypr.Monitor{
		{Name: "HDMI-A-1", DPMSStatus: true},
		{Name: "HDMI-A-2", DPMSStatus: true},
	}, now); ok {
		t.Fatal("an output lit without dropping its link is a real wake")
	}
	if _, ok := flaps.RelitDuringSleep([]hypr.Monitor{{Name: "HDMI-A-2"}}, now); ok {
		t.Fatal("nothing lit is no relight")
	}
}

func TestLinkFlapsForgetsOldDropsAndExplainsOneRelightPerDrop(t *testing.T) {
	now := time.Now()
	flaps := newLinkFlaps()
	flaps.Removed("HDMI-A-1", now.Add(-displayFlapWindow-time.Second))
	lit := []hypr.Monitor{{Name: "HDMI-A-1", DPMSStatus: true}}
	if _, ok := flaps.RelitDuringSleep(lit, now); ok {
		t.Fatal("a relight long after the drop is a real wake")
	}

	flaps.Removed("HDMI-A-1", now)
	relit, ok := flaps.RelitDuringSleep(lit, now)
	if !ok {
		t.Fatal("a fresh drop should explain the relight")
	}
	flaps.Consume(relit)
	if _, ok := flaps.RelitDuringSleep(lit, now); ok {
		t.Fatal("a consumed drop must not explain a second relight")
	}

	flaps.Removed("HDMI-A-1", now)
	flaps.Reset()
	if _, ok := flaps.RelitDuringSleep(lit, now); ok {
		t.Fatal("reset must forget drops")
	}
}

// A link that goes down in standby is not a display that cannot hold its
// settings, however soon after connecting it happens.
func TestFallbackDoesNotMarkALinkDropWhileDisplaysSleep(t *testing.T) {
	f, c := trackerAt("", t)
	p, lg, msi := fallbackDesk()
	f.apply(p, []hypr.Monitor{lg, msi})

	f.observeEvent(msiEvent(hypr.EventMonitorAdded), c.now(), true)
	c.advance(time.Second)
	if f.observeEvent(msiEvent(hypr.EventMonitorRemoved), c.now(), true) {
		t.Fatal("a drop while the displays sleep must not ask for a gentle wake")
	}
	if bounce(f, c) != true {
		t.Fatal("the same bounce while awake should still ask for a gentle wake")
	}
}

// issue136Desk is the reporter's desk: a Philips on HDMI-A-1 that drops its
// HDMI link in DPMS standby, and a second display that sleeps quietly.
func issue136Desk() []hypr.Monitor {
	return []hypr.Monitor{
		{Name: "HDMI-A-1", Description: "Philips Consumer Electronics Company PHL 278E9Q AU01", Make: "Philips Consumer Electronics Company", Model: "PHL 278E9Q", Serial: "AU01",
			Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1, DPMSStatus: true},
		{Name: "HDMI-A-2", Description: "Dell Inc. DELL P2419H CN02", Make: "Dell Inc.", Model: "DELL P2419H", Serial: "CN02",
			Width: 1920, Height: 1080, RefreshRate: 60, X: 1920, Scale: 1, DPMSStatus: true},
	}
}

func asleep(monitors []hypr.Monitor) []hypr.Monitor {
	out := append([]hypr.Monitor(nil), monitors...)
	for i := range out {
		out[i].DPMSStatus = false
	}
	return out
}

func philipsDropped(desk []hypr.Monitor) []hypr.Monitor {
	return []hypr.Monitor{asleep(desk)[1]}
}

// Hyprland re-adds the Philips with DPMS on; the other display stays dark.
func philipsRelit(desk []hypr.Monitor) []hypr.Monitor {
	out := asleep(desk)
	out[0].DPMSStatus = true
	return out
}

func philipsEvent(kind string) string {
	return kind + "v2>>1,HDMI-A-1,Philips Consumer Electronics Company PHL 278E9Q AU01"
}

func dpmsOffCount(t *testing.T, path string, name string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "dispatch dpms off "+name+"\n")
}

// The loop in #136: the lock blanks the displays, the Philips drops its link
// and Hyprland re-adds it lit. Reconciling that as a wake lit the lock screen
// every 20 seconds. Every relight must go back to sleep, with no reconcile and
// no other display touched.
func TestRunKeepsTheLockScreenDarkWhenADisplayDropsItsLinkInStandby(t *testing.T) {
	desk := issue136Desk()
	connect := listenMonitorEvents(t)
	env := newRunTestEnv(t, desk)
	defer env.stop()
	send := connect()
	defer func() {
		if t.Failed() {
			t.Logf("daemon logs:\n%s", env.logs.all())
		}
	}()
	waitFor(t, time.Second, func() bool { return env.logs.contains("applied profile: Home") }, "startup apply")
	reloads := reloadCount(env.logPath)

	// The first drop lands before any poll has seen the lock blank the
	// displays: its own probe is the first to see them asleep.
	for cycle := 1; cycle <= 4; cycle++ {
		if err := writeMonitorState(env.monitorStatePath, philipsDropped(desk)); err != nil {
			t.Fatal(err)
		}
		send("monitorremoved>>HDMI-A-1")
		send(philipsEvent("monitorremoved"))
		if cycle == 1 {
			waitFor(t, time.Second, func() bool { return env.logs.contains("display sleep detected") }, "sleep seen by the drop's probe")
		}
		time.Sleep(2 * env.svc.cfg.Debounce)
		if err := writeMonitorState(env.monitorStatePath, philipsRelit(desk)); err != nil {
			t.Fatal(err)
		}
		send("monitoradded>>HDMI-A-1")
		send(philipsEvent("monitoradded"))
		waitFor(t, time.Second, func() bool { return dpmsOffCount(t, env.logPath, "HDMI-A-1") == cycle }, "relit Philips put back to sleep")
		// The re-assert lands.
		if err := writeMonitorState(env.monitorStatePath, asleep(desk)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * env.svc.cfg.Debounce)
	}

	time.Sleep(3 * env.svc.cfg.WakeSettle)
	if env.logs.contains("display wake detected") || env.logs.contains("triggered: display-wake") {
		t.Fatal("a link flap in standby was reconciled as a display wake")
	}
	if got := reloadCount(env.logPath); got != reloads {
		t.Fatalf("link flaps reconciled a profile: reloads = %d, want %d", got, reloads)
	}
	if hyprctlLogContains(env.logPath, "dispatch dpms off HDMI-A-2") || hyprctlLogContains(env.logPath, "dispatch dpms off\n") {
		t.Fatal("only the relit display may be put back to sleep")
	}
	if hyprctlLogContains(env.logPath, "dispatch dpms on") {
		t.Fatal("the daemon woke displays during a lock-screen link flap")
	}
	if strings.Count(env.logs.all(), "display link flap during sleep; keeping displays asleep: HDMI-A-1") != 4 {
		t.Fatal("every flap should be logged")
	}
	if env.logs.contains("will wake at about 60 Hz first") {
		t.Fatal("a standby link drop marked the display for a gentle wake")
	}

	// Unlocking lights both displays: that is a real wake and reconciles.
	if err := writeMonitorState(env.monitorStatePath, desk); err != nil {
		t.Fatal(err)
	}
	send("monitoradded>>HDMI-A-2")
	waitFor(t, time.Second, func() bool { return env.logs.contains("triggered: display-wake") }, "unlock wakes")
	waitFor(t, time.Second, func() bool {
		return strings.Count(env.logs.all(), "automatic reconciliation completed") >= 2
	}, "wake reconciliation")
}

// A display plugged in while the lock has the others blanked has never
// dropped its link, so it still wakes and gets a layout, and the layout holds
// after unlock.
func TestRunStillReconcilesANewDisplayPluggedInWhileLocked(t *testing.T) {
	desk := issue136Desk()
	connect := listenMonitorEvents(t)
	env := newRunTestEnv(t, desk)
	defer env.stop()
	send := connect()
	defer func() {
		if t.Failed() {
			t.Logf("daemon logs:\n%s", env.logs.all())
		}
	}()
	waitFor(t, time.Second, func() bool { return env.logs.contains("applied profile: Home") }, "startup apply")

	// A flap first, so a drop is on record when the new display arrives.
	if err := writeMonitorState(env.monitorStatePath, philipsDropped(desk)); err != nil {
		t.Fatal(err)
	}
	send(philipsEvent("monitorremoved"))
	waitFor(t, time.Second, func() bool { return env.logs.contains("display sleep detected") }, "sleep")
	if err := writeMonitorState(env.monitorStatePath, philipsRelit(desk)); err != nil {
		t.Fatal(err)
	}
	send(philipsEvent("monitoradded"))
	waitFor(t, time.Second, func() bool { return env.logs.contains("display link flap during sleep") }, "flap kept asleep")
	if err := writeMonitorState(env.monitorStatePath, asleep(desk)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * env.svc.cfg.Debounce)

	projector := hypr.Monitor{Name: "DP-1", Description: "Acme Projector PJ1 X9", Make: "Acme", Model: "Projector PJ1", Serial: "X9",
		Width: 1920, Height: 1080, RefreshRate: 60, X: 3840, Scale: 1, DPMSStatus: true}
	withProjector := append(asleep(desk), projector)
	if err := writeMonitorState(env.monitorStatePath, withProjector); err != nil {
		t.Fatal(err)
	}
	send("monitoraddedv2>>3,DP-1,Acme Projector PJ1 X9")
	waitFor(t, time.Second, func() bool { return env.logs.contains("display wake detected") }, "new display wakes")
	waitFor(t, 2*time.Second, func() bool {
		return strings.Count(env.logs.all(), "automatic reconciliation completed") >= 2
	}, "new display reconciled")
	if dpmsOffCount(t, env.logPath, "DP-1") != 0 {
		t.Fatal("a newly connected display was put to sleep as a link flap")
	}

	// The lock blanks everything again, then the user unlocks.
	if err := writeMonitorState(env.monitorStatePath, asleep(withProjector)); err != nil {
		t.Fatal(err)
	}
	send("monitoradded>>HDMI-A-2")
	waitFor(t, time.Second, func() bool { return strings.Count(env.logs.all(), "display sleep detected") >= 2 }, "sleep again")
	awake := append(append([]hypr.Monitor(nil), desk...), projector)
	if err := writeMonitorState(env.monitorStatePath, awake); err != nil {
		t.Fatal(err)
	}
	send("monitoradded>>HDMI-A-2")
	waitFor(t, time.Second, func() bool { return strings.Count(env.logs.all(), "display wake detected") >= 2 }, "unlock wakes")
	waitFor(t, 2*time.Second, func() bool {
		return strings.Count(env.logs.all(), "automatic reconciliation completed") >= 3
	}, "unlock reconciled")
	rendered, err := os.ReadFile(env.monitorsConfPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rendered), "Acme Projector PJ1 X9") {
		t.Fatalf("the display plugged in while locked has no layout:\n%s", rendered)
	}
}
