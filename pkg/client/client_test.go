package client

import (
	"bufio"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/testutil"
)

func TestNew(t *testing.T) {
	client := New("/tmp/kcd.sock")
	if client.SocketPath != "/tmp/kcd.sock" {
		t.Fatalf("SocketPath = %q", client.SocketPath)
	}
}

func TestHelloUsesCurrentAPIVersion(t *testing.T) {
	socketPath := filepath.Join(testutil.ShortTempDir(t), "kcd.sock")
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()

		var request ipc.Request
		if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
			serverErr <- err
			return
		}
		var payload ipc.HelloPayload
		if err := json.Unmarshal(request.Payload, &payload); err != nil {
			serverErr <- err
			return
		}
		if request.Command != ipc.CmdHello || payload.Client != "pkg/client" || len(payload.APIVersions) != 1 || payload.APIVersions[0] != APIVersion {
			serverErr <- errUnexpectedHelloRequest
			return
		}
		response := ipc.Response{OK: true}
		response.Data, _ = json.Marshal(ipc.HelloResponse{APIVersion: APIVersion, DaemonVersion: "test"})
		serverErr <- json.NewEncoder(conn).Encode(response)
	}()

	client := New(socketPath)
	client.Timeout = time.Second
	hello, err := client.Hello()
	if err != nil {
		t.Fatal(err)
	}
	if hello.APIVersion != APIVersion {
		t.Fatalf("APIVersion = %d, want %d", hello.APIVersion, APIVersion)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestClipboardPushResultDecodesDeviceFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		data ipc.ClipboardPushResponse
		// omitData simulates an old daemon replying with no data for text.
		omitData bool
		want     ipc.ClipboardPushResponse
	}{
		{
			name: "text carries device id and name",
			data: ipc.ClipboardPushResponse{Kind: "text", DeviceID: "dev-1", DeviceName: "itel RS4"},
			want: ipc.ClipboardPushResponse{Kind: "text", DeviceID: "dev-1", DeviceName: "itel RS4"},
		},
		{
			name: "image carries device id and name",
			data: ipc.ClipboardPushResponse{Kind: "image", File: "clipboard-20261213-153045.png", DeviceID: "dev-1", DeviceName: "itel RS4"},
			want: ipc.ClipboardPushResponse{Kind: "image", File: "clipboard-20261213-153045.png", DeviceID: "dev-1", DeviceName: "itel RS4"},
		},
		{
			name: "none carries device id and name",
			data: ipc.ClipboardPushResponse{Kind: "none", DeviceID: "dev-1", DeviceName: "itel RS4"},
			want: ipc.ClipboardPushResponse{Kind: "none", DeviceID: "dev-1", DeviceName: "itel RS4"},
		},
		{
			name:     "omitted data defaults to text",
			omitData: true,
			want:     ipc.ClipboardPushResponse{Kind: "text"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socketPath := filepath.Join(testutil.ShortTempDir(t), "kcd.sock")
			var lc net.ListenConfig
			listener, err := lc.Listen(t.Context(), "unix", socketPath)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					func(conn net.Conn) {
						defer conn.Close()
						var request ipc.Request
						if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
							return
						}
						response := ipc.Response{OK: true}
						if !tc.omitData {
							response.Data, _ = json.Marshal(tc.data)
						}
						_ = json.NewEncoder(conn).Encode(response)
					}(conn)
				}
			}()

			client := New(socketPath)
			client.Timeout = time.Second
			got, err := client.ClipboardPushResult("dev-1")
			if err != nil {
				t.Fatalf("ClipboardPushResult: %v", err)
			}
			if got != tc.want {
				t.Errorf("ClipboardPushResult = %+v, want %+v", got, tc.want)
			}
			if err := client.ClipboardPush("dev-1"); err != nil {
				t.Errorf("ClipboardPush (signature unchanged): %v", err)
			}
		})
	}
}

var errUnexpectedHelloRequest = errorString("unexpected hello request")

type errorString string

func (e errorString) Error() string { return string(e) }
