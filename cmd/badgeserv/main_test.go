package main

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// runMain runs main with args, and returns its exit code.
func runMain(t *testing.T, args ...string) <-chan int {
	t.Helper()
	t.Setenv("BADGESERV_CONFIGFILE", "")
	t.Setenv("HOME", t.TempDir())
	oldArgs := os.Args
	os.Args = append([]string{"badgeserv"}, args...)
	codes := make(chan int, 1)
	exit = func(code int) { codes <- code }
	t.Cleanup(func() {
		os.Args = oldArgs
		exit = os.Exit
	})
	go main()
	return codes
}

func TestMain_Exits(t *testing.T) {
	if code := <-runMain(t, "debug", "assets", "list"); code != 0 {
		t.Errorf("got %d", code)
	}
}

func TestMain_SIGTERM(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()

	codes := runMain(t, "api", "--host=127.0.0.1", "--port="+port)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if resp, err := http.Get("http://127.0.0.1:" + port + "/-/ready"); err == nil { //nolint:noctx
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server didn't start")
		}
	}
	// main handles the signal, so it doesn't end the test.
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-codes:
		if code != 0 {
			t.Errorf("got %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("didn't exit on SIGTERM")
	}
}
