package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// A call that misses its deadline must leave the connection usable: the late
// reply is dropped and the next call gets its own answer. Losing the
// connection instead would also lose ownership of an interactive preview, and
// the TUI keeps a connection whose calls time out, so it would stay stuck.
func TestClientRecoversAfterTimedOutCall(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	client := NewClient(clientConn)

	resume := make(chan struct{})
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- func() error {
			decoder := json.NewDecoder(serverConn)
			encoder := json.NewEncoder(serverConn)
			var first Request
			if err := decoder.Decode(&first); err != nil {
				return err
			}
			late, err := json.Marshal(Response{Type: "response", ProtocolVersion: ProtocolVersion, ID: first.ID})
			if err != nil {
				return err
			}
			// Half of the late reply arrives before the deadline, the rest after.
			half := len(late) / 2
			if _, err := serverConn.Write(late[:half]); err != nil {
				return err
			}
			<-resume

			var second Request
			if err := decoder.Decode(&second); err != nil {
				return err
			}
			if _, err := serverConn.Write(append(late[half:], '\n')); err != nil {
				return err
			}
			if err := encoder.Encode(Event{Type: "event", Event: EventStatus, Data: json.RawMessage(`{}`)}); err != nil {
				return err
			}
			return encoder.Encode(Response{
				Type:            "response",
				ProtocolVersion: ProtocolVersion,
				ID:              second.ID,
				Result:          json.RawMessage(`{"version":"after-timeout"}`),
			})
		}()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err := client.Status(ctx)
	cancel()
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("first call should time out, got %v", err)
	}
	close(resume)

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	document, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("call after a timed-out call failed: %v", err)
	}
	if document.Version != "after-timeout" {
		t.Fatalf("got the wrong reply: %+v", document)
	}
	if err := <-serverErr; err != nil {
		t.Fatalf("server: %v", err)
	}
}
