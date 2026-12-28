package daemon

import (
	"bytes"
	"net"
	"strings"
	"testing"
)

func TestProxyDrainsPendingResponsesOnEOF(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	go func() {
		buf := make([]byte, 1024)
		_, _ = server.Read(buf)
		_, _ = server.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}` + "\n"))
		server.Close()
	}()

	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n")
	var out bytes.Buffer
	dialed := false
	err := Proxy(in, &out, func() (net.Conn, error) {
		if dialed {
			return nil, net.ErrClosed
		}
		dialed = true
		return client, nil
	})
	if err != nil {
		t.Fatalf("Proxy returned unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), `"id":1`) {
		t.Fatalf("expected pending response to be drained on EOF, got %q", out.String())
	}
}
