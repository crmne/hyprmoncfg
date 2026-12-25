package omarchywatch

import (
	"context"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	systemdName      = "org.freedesktop.systemd1"
	systemdPath      = dbus.ObjectPath("/org/freedesktop/systemd1")
	systemdManager   = systemdName + ".Manager"
	systemdCallLimit = 5 * time.Second
)

// watchLaunches reports each new user scope that carries the watcher's
// description. It returns nil when the user manager cannot be watched, and the
// channel closes when the connection is lost or ctx ends.
func watchLaunches(ctx context.Context) <-chan struct{} {
	// A connection of its own: the subscription ends with it.
	conn, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return nil
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	if err := subscribeToUnits(ctx, conn); err != nil {
		_ = conn.Close()
		return nil
	}

	launches := make(chan struct{}, 1)
	go func() {
		defer close(launches)
		defer conn.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case signal, ok := <-signals:
				if !ok {
					return
				}
				path, ok := newScope(signal)
				if !ok || !describesWatcher(ctx, conn, path) {
					continue
				}
				select {
				case launches <- struct{}{}:
				default: // A check is already due.
				}
			}
		}
	}()
	return launches
}

func subscribeToUnits(ctx context.Context, conn *dbus.Conn) error {
	if err := conn.Auth(nil); err != nil {
		return err
	}
	if err := conn.Hello(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(systemdName),
		dbus.WithMatchObjectPath(systemdPath),
		dbus.WithMatchInterface(systemdManager),
		dbus.WithMatchMember("UnitNew"),
	); err != nil {
		return err
	}
	// systemd sends no unit signals until a client asks for them.
	return conn.Object(systemdName, systemdPath).
		CallWithContext(ctx, systemdManager+".Subscribe", 0).Err
}

// newScope returns the object path of the scope a UnitNew signal announces.
func newScope(signal *dbus.Signal) (dbus.ObjectPath, bool) {
	if signal == nil || signal.Name != systemdManager+".UnitNew" || len(signal.Body) != 2 {
		return "", false
	}
	name, ok := signal.Body[0].(string)
	if !ok || !strings.HasSuffix(name, ".scope") {
		return "", false
	}
	path, ok := signal.Body[1].(dbus.ObjectPath)
	return path, ok
}

// describesWatcher also accepts a scope whose description cannot be read, so
// that a failed read costs one check rather than a missed watcher.
func describesWatcher(ctx context.Context, conn *dbus.Conn, path dbus.ObjectPath) bool {
	ctx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	var description string
	err := conn.Object(systemdName, path).
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, systemdName+".Unit", "Description").
		Store(&description)
	return err != nil || description == watcherDescription
}
