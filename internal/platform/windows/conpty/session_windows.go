// Package conpty hosts local Windows console processes in a pseudoconsole.
package conpty

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = windows.NewLazySystemDLL("kernel32.dll")
var updateProcThreadAttribute = kernel32.NewProc("UpdateProcThreadAttribute")
var checkConPTY = sync.OnceValue(func() error {
	// The x/sys wrappers panic on a missing export (pre-Windows 10 1809).
	for _, name := range [...]string{"CreatePseudoConsole", "ResizePseudoConsole", "ClosePseudoConsole"} {
		if err := kernel32.NewProc(name).Find(); err != nil {
			return fmt.Errorf("conpty: %w", err)
		}
	}
	return nil
})

// Session is a raw, bidirectional VT byte stream. Call Close to release it.
// Keep reading on a separate goroutine until EOF on natural exit: Done signals
// the root process, not the end of output. Close before EOF is cancellation
// and may discard unread output. Neither Read nor Write belongs on a UI thread.
type Session struct {
	input, output *os.File
	job           windows.Handle
	done, stopped chan struct{}
	exitCode      uint32 // published by closing done

	consoleMu sync.Mutex // excludes Resize while detaching the HPCON
	console   windows.Handle
	closeOnce sync.Once
	jobOnce   sync.Once
}

// Start creates a console of 2–500 columns and 1–300 rows and runs exe in cwd
// (empty inherits the working directory). args excludes argv[0]. A nil env
// inherits the parent environment; otherwise env is the full child environment.
// exe is the executable path, not a command line; PATH is not consulted.
func Start(exe, cwd string, args, env []string, cols, rows int) (_ *Session, err error) {
	size, err := dimensions(cols, rows)
	if err != nil {
		return nil, err
	}
	if exe == "" {
		return nil, errors.New("conpty: empty executable path")
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, fmt.Errorf("conpty: executable path: %w", err)
	}
	cmd, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return nil, fmt.Errorf("conpty: command line: %w", err)
	}
	var dir *uint16
	if cwd != "" {
		if dir, err = windows.UTF16PtrFromString(cwd); err != nil {
			return nil, fmt.Errorf("conpty: working directory: %w", err)
		}
	}
	environment, err := environmentBlock(env)
	if err != nil {
		return nil, err
	}
	if err := checkConPTY(); err != nil {
		return nil, err
	}

	s := &Session{done: make(chan struct{}), stopped: make(chan struct{})}
	var process windows.ProcessInformation
	defer func() {
		if err == nil {
			return
		}
		// A failed assignment leaves a suspended process outside the job.
		// Break output backpressure first; keep input open through teardown
		// for the same reason as in Close.
		if s.output != nil {
			s.output.Close()
		}
		if process.Process != 0 {
			windows.TerminateProcess(process.Process, 1)
			windows.WaitForSingleObject(process.Process, windows.INFINITE)
			windows.CloseHandle(process.Process)
		}
		if s.job != 0 {
			s.closeJob()
		}
		if s.console != 0 {
			windows.ClosePseudoConsole(s.console)
		}
		if s.input != nil {
			s.input.Close()
		}
	}()

	s.job, err = newKillJob()
	if err != nil {
		return nil, err
	}
	if err := s.createConsole(size); err != nil {
		return nil, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, fmt.Errorf("conpty: initialize process attributes: %w", err)
	}
	defer attrs.Delete()
	// This attribute takes the HPCON value, not &HPCON. Call Win32 directly
	// to pass the integer handle without converting it to a Go pointer.
	ok, _, callErr := updateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attrs.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		uintptr(s.console), unsafe.Sizeof(s.console), 0, 0,
	)
	if ok == 0 {
		return nil, fmt.Errorf("conpty: set process pseudoconsole attribute: %w", callErr)
	}
	var startup windows.StartupInfoEx
	startup.ProcThreadAttributeList = attrs.List()
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// Reject inherited host stdio, especially when Guixu itself was launched
	// with redirected stdio. CREATE_NEW_CONSOLE would bypass the HPCON.
	startup.Flags = windows.STARTF_USESTDHANDLES
	startup.StdInput, startup.StdOutput, startup.StdErr = windows.InvalidHandle, windows.InvalidHandle, windows.InvalidHandle
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED
	if err := windows.CreateProcess(app, cmd, nil, nil, false, flags, environment, dir, &startup.StartupInfo, &process); err != nil {
		return nil, fmt.Errorf("conpty: create process: %w", err)
	}
	defer windows.CloseHandle(process.Thread)
	if err := windows.AssignProcessToJobObject(s.job, process.Process); err != nil {
		return nil, fmt.Errorf("conpty: assign process to job: %w", err)
	}
	if _, err := windows.ResumeThread(process.Thread); err != nil {
		return nil, fmt.Errorf("conpty: resume process: %w", err)
	}
	go s.watchExit(process.Process)
	return s, nil
}

func newKillJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("conpty: create job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, fmt.Errorf("conpty: configure kill-on-close job: %w", err)
	}
	return job, nil
}

func (s *Session) watchExit(process windows.Handle) {
	// Keep the process handle valid for both wait and exit-code retrieval.
	windows.WaitForSingleObject(process, windows.INFINITE)
	s.exitCode = ^uint32(0)
	windows.GetExitCodeProcess(process, &s.exitCode)
	windows.CloseHandle(process)
	close(s.done)

	// Kill surviving descendants even if the root has already exited.
	s.closeJob()
	s.consoleMu.Lock()
	console := s.console
	s.console = 0
	s.consoleMu.Unlock()
	// On older Windows this can wait for the final frame to be read. Do not
	// close the data pipes or hold the resize mutex here: the caller can
	// still drain to EOF, or interrupt the drain by calling Close.
	windows.ClosePseudoConsole(console)
	close(s.stopped)
}

// Read reads raw output, including VT escape sequences. On natural exit,
// callers should read until io.EOF before calling Close.
func (s *Session) Read(p []byte) (int, error) { return s.output.Read(p) }

// Write sends raw terminal input.
func (s *Session) Write(p []byte) (int, error) { return s.input.Write(p) }

// Resize updates the pseudoconsole dimensions.
func (s *Session) Resize(cols, rows int) error {
	size, err := dimensions(cols, rows)
	if err != nil {
		return err
	}
	s.consoleMu.Lock()
	defer s.consoleMu.Unlock()
	select {
	case <-s.done:
		return os.ErrClosed
	default:
	}
	if err := windows.ResizePseudoConsole(s.console, size); err != nil {
		return fmt.Errorf("conpty: resize: %w", err)
	}
	return nil
}

// Done closes once the root process exits and ExitCode is available. It may
// close before Read delivers the last frame.
func (s *Session) Done() <-chan struct{} { return s.done }

// ExitCode returns the root exit code, or 259 (STILL_ACTIVE) before Done closes.
func (s *Session) ExitCode() uint32 {
	select {
	case <-s.done:
		return s.exitCode
	default:
		return 259
	}
}

// Close cancels pending I/O, terminates the process tree, and waits for native
// teardown. It is idempotent and may block; call it off the UI thread.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		// Break output backpressure even if watchExit is already inside
		// ClosePseudoConsole. Cancel writes without closing the input handle:
		// on older conhost, an input EOF before teardown can hang that call.
		s.output.Close()
		s.input.SetWriteDeadline(time.Now())
		s.closeJob()
		<-s.stopped
		s.input.Close()
	})
}

func (s *Session) closeJob() {
	s.jobOnce.Do(func() { windows.CloseHandle(s.job) })
}

func dimensions(cols, rows int) (windows.Coord, error) {
	// A double-width character cannot be rendered in a one-column console.
	if cols < 2 || cols > 500 || rows < 1 || rows > 300 {
		return windows.Coord{}, fmt.Errorf("conpty: terminal size %dx%d outside 2–500 columns and 1–300 rows", cols, rows)
	}
	return windows.Coord{X: int16(cols), Y: int16(rows)}, nil
}

func environmentBlock(env []string) (*uint16, error) {
	if env == nil {
		return nil, nil
	}
	values := make(map[string]string, len(env))
	keys := make([]string, 0, len(env))
	for i, entry := range env {
		// A Windows per-drive working directory has a name such as =C:.
		end := strings.IndexByte(strings.TrimPrefix(entry, "="), '=')
		if end <= 0 || strings.IndexByte(entry, 0) >= 0 {
			return nil, fmt.Errorf("conpty: invalid environment entry %d", i)
		}
		if entry[0] == '=' {
			end++
		}
		key := strings.ToUpper(entry[:end])
		if _, exists := values[key]; !exists {
			keys = append(keys, key)
		}
		values[key] = entry
	}
	sort.Strings(keys)
	block := make([]uint16, 0, 2)
	for _, key := range keys {
		// NUL was checked before sorting, including in overridden entries.
		encoded, _ := windows.UTF16FromString(values[key])
		block = append(block, encoded...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	block = append(block, 0)
	return &block[0], nil
}
