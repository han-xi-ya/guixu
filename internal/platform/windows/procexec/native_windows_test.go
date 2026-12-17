package procexec

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/procinfo"
)

// Own a unique local pipe. No fixture ever connects to a real application's pipe.
func fixturePipe(t *testing.T, name string) <-chan string {
	t.Helper()
	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + name)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 256, 256, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		defer windows.CloseHandle(h)
		err := windows.ConnectNamedPipe(h, nil)
		if err != nil && err != windows.ERROR_PIPE_CONNECTED && err != windows.ERROR_NO_DATA {
			got <- err.Error()
			return
		}
		b := make([]byte, 256)
		var n uint32
		err = windows.ReadFile(h, b, &n, nil)
		if err != nil && err != windows.ERROR_BROKEN_PIPE && err != windows.ERROR_NO_DATA {
			got <- err.Error()
			return
		}
		got <- string(b[:n])
	}()
	return got
}

func readFixture(t *testing.T, got <-chan string, want string) {
	t.Helper()
	select {
	case s := <-got:
		if s != want {
			t.Fatalf("pipe received %q; want %q", s, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pipe timed out")
	}
}

func TestQuitPipeRejectsForeignOwnerBeforeWrite(t *testing.T) {
	name := fmt.Sprintf("guixu-fixture-%d-%d", os.Getpid(), time.Now().UnixNano())
	got := fixturePipe(t, name)
	if err := sendPipeLine(name, "quit\r\n", uint32(os.Getpid()+1)); err == nil {
		t.Fatal("foreign owner accepted")
	}
	readFixture(t, got, "")
}

func TestQuitDeliveredWithoutExitIsNotSuccess(t *testing.T) {
	p, err := procinfo.Query(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "{sid}"} {
		name := fmt.Sprintf("guixu-fixture-%d-%d.", os.Getpid(), time.Now().UnixNano())
		resolved := name
		if suffix != "" {
			resolved += u.User.Sid.String()
		}
		got := fixturePipe(t, resolved)
		const line = "fixture.quit||\r\n"
		if err := StopVerified(*p, "", name+suffix, line, false, time.Millisecond); err == nil {
			t.Fatal("delivery alone reported as exit")
		}
		readFixture(t, got, line)
	}
}

func TestResetRejectsChangedIdentity(t *testing.T) {
	p, err := procinfo.Query(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	p.StartedAt = p.StartedAt.Add(time.Second)
	if err := PostResetVerified(*p, "fixture-class", 2); !errors.Is(err, ErrPIDRecycled) {
		t.Fatalf("changed creation time: %v", err)
	}
}
