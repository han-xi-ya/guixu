package conpty

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const liveTimeout = 5 * time.Second

func await[T any](t *testing.T, ch <-chan T, operation string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(liveTimeout):
		t.Fatalf("timed out waiting for %s", operation)
		var zero T
		return zero
	}
}

func cmdSession(t *testing.T, cwd string, env, args []string) *Session {
	t.Helper()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Start(filepath.Join(system, "cmd.exe"), cwd, append([]string{"/d"}, args...), env, 120, 30)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeSession(t, s) })
	return s
}

func closeSession(t *testing.T, s *Session) {
	t.Helper()
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	await(t, closed, "Close")
}

func send(t *testing.T, s *Session, input string) {
	t.Helper()
	written := make(chan error, 1)
	go func() {
		_, err := io.WriteString(s, input+"\r")
		written <- err
	}()
	if err := await(t, written, "terminal input"); err != nil {
		t.Fatal(err)
	}
}

func readUntil(t *testing.T, s *Session, match func([]byte) bool) []byte {
	t.Helper()
	type result struct {
		data []byte
		err  error
	}
	ready := make(chan result, 1)
	go func() {
		var data []byte
		var buf [4096]byte
		for len(data) < 64<<10 {
			n, err := s.Read(buf[:])
			data = append(data, buf[:n]...)
			if match(data) || err != nil {
				ready <- result{data, err}
				return
			}
		}
		ready <- result{data, errors.New("matcher not found within 64 KiB")}
	}()
	r := await(t, ready, "terminal output")
	if !match(r.data) {
		t.Fatalf("terminal output %q, read error: %v", r.data, r.err)
	}
	return r.data
}

func readMarker(t *testing.T, s *Session, marker string) {
	t.Helper()
	readUntil(t, s, func(p []byte) bool { return bytes.Contains(p, []byte(marker)) })
}

func TestLiveCmdRoundTrip(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "marker.txt"), []byte("from-working-directory\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GUIXU_CONPTY_TEST_TAIL=final-terminal-line", "GUIXU_CONPTY_TEST_SIZE=size-query-finished")
	s := cmdSession(t, cwd, env, []string{"/k", "prompt", "pty-ready$G"})
	readMarker(t, s, "pty-ready>")

	// The marker is only in the file, not in the echoed input.
	send(t, s, "type marker.txt")
	readMarker(t, s, "from-working-directory")

	if err := s.Resize(137, 41); err != nil {
		t.Fatal(err)
	}
	// Query the real console from cmd. Labels vary by Windows language, so
	// require both numeric fields; a command echo cannot satisfy the match.
	// Resizing is asynchronous inside conhost, so query until it takes effect.
	const query = `%SystemRoot%\System32\mode.com con & echo %GUIXU_CONPTY_TEST_SIZE%`
	const padding = `(?:[ \t]|\x1b\[[0-9;]*[A-Za-z])*`
	lines := regexp.MustCompile(`:` + padding + `41(?:\r|\n|\x1b)`)
	columns := regexp.MustCompile(`:` + padding + `137(?:\r|\n|\x1b)`)
	observed := false
	for range 5 {
		send(t, s, query)
		out := readUntil(t, s, func(p []byte) bool { return bytes.Contains(p, []byte("size-query-finished")) })
		if lines.Match(out) && columns.Match(out) {
			observed = true
			break
		}
	}
	if !observed {
		t.Fatal("cmd never observed the resized console (137x41)")
	}

	// Do not start the final read until Done: neither the native teardown
	// nor Done may discard pending output from the exiting shell.
	send(t, s, "echo %GUIXU_CONPTY_TEST_TAIL% & exit /b 73")
	await(t, s.Done(), "root exit")
	if code := s.ExitCode(); code != 73 {
		t.Fatalf("exit code = %d, want 73", code)
	}
	type drained struct {
		data []byte
		err  error
	}
	final := make(chan drained, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(s, 64<<10))
		final <- drained{data, err}
	}()
	r := await(t, final, "output EOF")
	if r.err != nil || len(r.data) >= 64<<10 || !bytes.Contains(r.data, []byte("final-terminal-line")) {
		t.Fatalf("final output %q, read error: %v", r.data, r.err)
	}
}

func TestLiveCmdCloseProcessTree(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GUIXU_CONPTY_TEST_CMD="+filepath.Join(system, "cmd.exe"), "GUIXU_CONPTY_TEST_CHILD=descendant-running")
	s := cmdSession(t, t.TempDir(), env, []string{"/k", "prompt", "pty-ready$G"})
	readMarker(t, s, "pty-ready>")
	send(t, s, `start "" /b "%GUIXU_CONPTY_TEST_CMD%" /d /k echo %GUIXU_CONPTY_TEST_CHILD%`)
	readMarker(t, s, "descendant-running")

	// Obtain process handles while they are demonstrably alive, avoiding
	// PID reuse and exposing a process that survived Close.
	var list struct {
		assigned, count uint32
		pids            [4]uintptr
	}
	if err := windows.QueryInformationJobObject(s.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil); err != nil {
		t.Fatal(err)
	}
	if list.count != 2 {
		t.Fatalf("expected the root and descendant cmd processes, got %d", list.count)
	}
	var processes []windows.Handle
	for _, pid := range list.pids[:list.count] {
		process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(process)
		processes = append(processes, process)
	}

	reading := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, s)
		reading <- err
	}()
	closeSession(t, s)
	if err := await(t, reading, "reader cancellation"); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Fatalf("read after Close: %v", err)
	}
	await(t, s.Done(), "root shutdown")
	for i, process := range processes {
		state, err := windows.WaitForSingleObject(process, uint32(liveTimeout/time.Millisecond))
		if err != nil || state != windows.WAIT_OBJECT_0 {
			t.Errorf("cmd process %d survived Close (wait state %d, err %v)", list.pids[i], state, err)
		}
	}
	if err := s.Resize(80, 24); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("resize after Close: %v", err)
	}
}

func TestLiveCmdCloseWithoutDraining(t *testing.T) {
	cwd := t.TempDir()
	const loop = "@echo off\r\necho %GUIXU_CONPTY_TEST_LOOP%\r\n:loop\r\nfor /l %%i in (1,1,10000) do @echo output-without-a-reader\r\ngoto loop\r\n"
	if err := os.WriteFile(filepath.Join(cwd, "loop.cmd"), []byte(loop), 0600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GUIXU_CONPTY_TEST_LOOP=loop-running")
	s := cmdSession(t, cwd, env, []string{"/c", `.\loop.cmd`})
	readMarker(t, s, "loop-running")

	writing := make(chan error, 1)
	go func() {
		_, err := s.Write(bytes.Repeat([]byte{'x'}, 2<<20))
		writing <- err
	}()
	select {
	case err := <-writing:
		t.Fatalf("write completed before shutdown: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	closeSession(t, s)
	if err := await(t, writing, "writer cancellation"); err == nil {
		t.Fatal("pending write succeeded after cancellation")
	}
	await(t, s.Done(), "shutdown with undrained output")
}

func TestLiveCmdCloseDuringStartup(t *testing.T) {
	s := cmdSession(t, t.TempDir(), nil, nil)
	closeSession(t, s)
	await(t, s.Done(), "shutdown during startup")
}
