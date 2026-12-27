package omarchywatch

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeSystemd stands in for the user manager: it reports launches, runs at most
// one watcher and counts how often the owner lists units.
type fakeSystemd struct {
	mu            sync.Mutex
	launches      chan struct{}
	subscriptions int
	unreachable   bool
	checks        int
	running       bool
	failing       bool
}

func (f *fakeSystemd) watch(context.Context) <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unreachable {
		return nil
	}
	f.subscriptions++
	f.launches = make(chan struct{}, 1)
	return f.launches
}

func (f *fakeSystemd) check(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	if f.failing {
		return false, errors.New("systemd is busy")
	}
	stopped := f.running
	f.running = false
	return stopped, nil
}

// report announces a watcher scope, which may not be active yet.
func (f *fakeSystemd) report() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.launches <- struct{}{}
}

func (f *fakeSystemd) startWatcher() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
}

func (f *fakeSystemd) setUnreachable(unreachable bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unreachable = unreachable
	if unreachable && f.launches != nil {
		close(f.launches)
		f.launches = nil
	}
}

func (f *fakeSystemd) setFailing(failing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = failing
}

func (f *fakeSystemd) counts() (checks, subscriptions int, running bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.subscriptions, f.running
}

func startWatchedOwner(t *testing.T, systemd *fakeSystemd) {
	t.Helper()
	owner := &Owner{
		systemctl:    "systemctl",
		launcher:     "uwsm-app",
		watcher:      watcherCommand,
		pollInterval: defaultPollInterval,
		logf:         func(string, ...any) {},
		sessionAlive: func() bool { return false },
		launches:     systemd.watch,
		check:        systemd.check,
	}
	owner.Start(t.Context())
	t.Cleanup(func() { _ = owner.Release(context.Background()) })
}

func after(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestOwnerDoesNotListUnitsEverySecondWhileIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(time.Hour)
		if checks, _, _ := systemd.counts(); checks < 59 || checks > 62 {
			t.Fatalf("listed units %d times in an idle hour, want about once a minute", checks)
		}
	})
}

func TestOwnerStopsReportedWatcherAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(10*time.Minute + 30*time.Second)

		systemd.startWatcher()
		systemd.report()
		synctest.Wait() // No time passes.
		if _, _, running := systemd.counts(); running {
			t.Fatal("a reported watcher was not stopped at once")
		}
	})
}

func TestOwnerWaitsForReportedWatcherThatIsStillStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(90 * time.Second)

		systemd.report()
		after(3500 * time.Millisecond)
		systemd.startWatcher()
		after(time.Second)
		if _, _, running := systemd.counts(); running {
			t.Fatal("watcher still ran a second after its scope became active")
		}

		after(time.Minute)
		before, _, _ := systemd.counts()
		after(10 * time.Minute)
		if checks, _, _ := systemd.counts(); checks-before > 11 {
			t.Fatalf("listed units %d times in ten idle minutes after a launch", checks-before)
		}
	})
}

func TestOwnerStopsUnreportedWatcherWithinAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(5*time.Minute + 10*time.Second)
		systemd.startWatcher()
		after(time.Minute)
		if _, _, running := systemd.counts(); running {
			t.Fatal("the safety check missed a running watcher")
		}
	})
}

func TestOwnerChecksEverySecondWithoutReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{unreachable: true}
		startWatchedOwner(t, systemd)
		after(time.Minute + 100*time.Millisecond)
		systemd.startWatcher()
		after(time.Second)
		if _, _, running := systemd.counts(); running {
			t.Fatal("watcher ran for more than a second while systemd could not be watched")
		}

		systemd.setUnreachable(false)
		after(2 * time.Second)
		if _, subscriptions, _ := systemd.counts(); subscriptions != 1 {
			t.Fatalf("subscribed %d times once systemd could be watched, want once", subscriptions)
		}
	})
}

func TestOwnerRecoversWhenReportsStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(5*time.Minute + 10*time.Second)

		systemd.setUnreachable(true)
		synctest.Wait()
		systemd.startWatcher()
		after(time.Second)
		before, _, running := systemd.counts()
		if running {
			t.Fatal("watcher ran for more than a second after systemd's reports stopped")
		}
		after(time.Minute)
		if checks, _, _ := systemd.counts(); checks-before != 60 {
			t.Fatalf("checked %d times in a minute without reports, want once a second", checks-before)
		}

		systemd.setUnreachable(false)
		after(2 * time.Second)
		if _, subscriptions, _ := systemd.counts(); subscriptions != 2 {
			t.Fatalf("subscribed %d times, want twice", subscriptions)
		}
	})
}

func TestOwnerRetriesAFailedCheckAfterASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemd := &fakeSystemd{}
		startWatchedOwner(t, systemd)
		after(90 * time.Second)

		systemd.startWatcher()
		systemd.setFailing(true)
		systemd.report()
		after(20 * time.Second)
		systemd.setFailing(false)
		after(time.Second)
		if _, _, running := systemd.counts(); running {
			t.Fatal("a failed stop was not retried within a second")
		}
	})
}

func TestNewScopeAcceptsOnlyScopeAnnouncements(t *testing.T) {
	path := dbus.ObjectPath("/org/freedesktop/systemd1/unit/app_2escope")
	for name, tc := range map[string]struct {
		signal *dbus.Signal
		want   bool
	}{
		"nothing":        {nil, false},
		"a scope":        {&dbus.Signal{Name: systemdManager + ".UnitNew", Body: []any{"app.scope", path}}, true},
		"a service":      {&dbus.Signal{Name: systemdManager + ".UnitNew", Body: []any{"app.service", path}}, false},
		"a removed unit": {&dbus.Signal{Name: systemdManager + ".UnitRemoved", Body: []any{"app.scope", path}}, false},
		"another body":   {&dbus.Signal{Name: systemdManager + ".UnitNew", Body: []any{"app.scope"}}, false},
	} {
		unit, got := newScope(tc.signal)
		if got != tc.want {
			t.Errorf("%s: newScope = %v, want %v", name, got, tc.want)
		}
		if tc.want && unit != "app.scope" {
			t.Errorf("%s: newScope = %q, want %q", name, unit, "app.scope")
		}
	}
}

// userManager answers for systemd on a private bus. Like systemd, it stays
// silent until a client subscribes, loads a unit when a property is read on
// its object path, and announces every load with UnitNew.
type userManager struct {
	conn         *dbus.Conn
	subscribed   atomic.Bool
	mu           sync.Mutex
	units        map[string]dbus.ObjectPath
	loaded       map[string]bool
	descriptions map[dbus.ObjectPath]string
	reloads      int
}

func (m *userManager) Subscribe() *dbus.Error {
	m.subscribed.Store(true)
	return nil
}

func (m *userManager) GetUnit(name string) (dbus.ObjectPath, *dbus.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path, ok := m.units[name]
	if !ok || !m.loaded[name] {
		return "", dbus.NewError(systemdName+".NoSuchUnit", []any{"Unit " + name + " not loaded."})
	}
	return path, nil
}

func (m *userManager) Get(msg dbus.Message, iface, property string) (dbus.Variant, *dbus.Error) {
	path, _ := msg.Headers[dbus.FieldPath].Value().(dbus.ObjectPath)
	m.mu.Lock()
	var name string
	for unit, unitPath := range m.units {
		if unitPath == path {
			name = unit
			break
		}
	}
	description, found := m.descriptions[path]
	reload := name != "" && !m.loaded[name]
	if reload {
		m.loaded[name] = true
		m.reloads++
	}
	m.mu.Unlock()

	if reload {
		if err := m.conn.Emit(systemdPath, systemdManager+".UnitNew", name, path); err != nil {
			return dbus.Variant{}, dbus.MakeFailedError(err)
		}
	}
	if name == "" || !found || iface != systemdName+".Unit" || property != "Description" {
		return dbus.Variant{}, dbus.MakeFailedError(errors.New("no such unit"))
	}
	return dbus.MakeVariant(description), nil
}

func (m *userManager) launch(t *testing.T, unit string, path dbus.ObjectPath) {
	t.Helper()
	m.mu.Lock()
	m.units[unit] = path
	m.loaded[unit] = true
	m.mu.Unlock()
	m.announce(t, unit, path)
}

// collect drops a unit from the loaded set and announces it anyway, which is
// what systemctl stop leaves behind for a --collect scope.
func (m *userManager) collect(t *testing.T, unit string, path dbus.ObjectPath) {
	t.Helper()
	m.mu.Lock()
	m.loaded[unit] = false
	m.mu.Unlock()
	m.announce(t, unit, path)
}

func (m *userManager) announce(t *testing.T, unit string, path dbus.ObjectPath) {
	t.Helper()
	if !m.subscribed.Load() {
		return
	}
	if err := m.conn.Emit(systemdPath, systemdManager+".UnitNew", unit, path); err != nil {
		t.Fatal(err)
	}
}

func (m *userManager) reloadCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reloads
}

func TestWatchLaunchesReportsOnlyTheWatchersScope(t *testing.T) {
	address, stopBus := privateBus(t)
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	const units = "/org/freedesktop/systemd1/unit/"
	manager := &userManager{
		conn:   conn,
		units:  map[string]dbus.ObjectPath{},
		loaded: map[string]bool{},
		descriptions: map[dbus.ObjectPath]string{
			units + "terminal":  "Terminal",
			units + "lookalike": watcherDescription + "-extra",
			units + "service":   watcherDescription,
			units + "watcher":   watcherDescription,
		},
	}
	if err := conn.Export(manager, systemdPath, systemdManager); err != nil {
		t.Fatal(err)
	}
	if err := conn.ExportSubtree(manager, "/org/freedesktop/systemd1/unit", "org.freedesktop.DBus.Properties"); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("own %s: %v, %v", systemdName, reply, err)
	}

	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	launches := watchLaunches(t.Context())
	if launches == nil {
		t.Fatal("could not watch the user manager")
	}

	manager.launch(t, "terminal.scope", units+"terminal")
	manager.launch(t, "lookalike.scope", units+"lookalike")
	manager.launch(t, "watcher.service", units+"service")
	select {
	case <-launches:
		t.Fatal("reported a unit that is not the watcher's scope")
	case <-time.After(300 * time.Millisecond):
	}

	manager.launch(t, "watcher.scope", units+"watcher")
	expectLaunch(t, launches)
	manager.launch(t, "gone.scope", units+"gone")
	expectLaunch(t, launches)

	manager.collect(t, "watcher.scope", units+"watcher")
	select {
	case <-launches:
		t.Fatal("reported a watcher scope systemd already unloaded")
	case <-time.After(300 * time.Millisecond):
	}
	if reloads := manager.reloadCount(); reloads != 0 {
		t.Fatalf("reloaded an unloaded unit %d times", reloads)
	}

	stopBus()
	select {
	case _, open := <-launches:
		if open {
			t.Fatal("reported a launch after the bus went away")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reports stayed open after the bus went away")
	}
	if watchLaunches(t.Context()) != nil {
		t.Fatal("watching a bus that is gone succeeded")
	}
}

func expectLaunch(t *testing.T, launches <-chan struct{}) {
	t.Helper()
	select {
	case _, open := <-launches:
		if !open {
			t.Fatal("reports ended early")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the launch was not reported")
	}
}

func privateBus(t *testing.T) (string, func()) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is required for the systemd signal check")
	}
	// Socket paths are short; a test's own temporary directory may not be.
	dir, err := os.MkdirTemp("", "bus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	config := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(config, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=`+filepath.Join(dir, "bus")+`</listen>
  <policy context="default"><allow send_destination="*"/><allow eavesdrop="false"/><allow own="*"/></policy>
</busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(daemon, "--config-file="+config, "--nofork", "--print-address")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(address), stop
}
