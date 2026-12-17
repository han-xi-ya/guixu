package conpty

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (s *Session) createConsole(size windows.Coord) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("conpty: get current user's SID: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return fmt.Errorf("conpty: construct pipe security descriptor: %w", err)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))

	input, inRead, err := newPipe(&sa, windows.PIPE_ACCESS_INBOUND, windows.GENERIC_WRITE)
	if err != nil {
		return fmt.Errorf("conpty: create input pipe: %w", err)
	}
	s.input = input
	defer windows.CloseHandle(inRead)
	output, outWrite, err := newPipe(&sa, windows.PIPE_ACCESS_OUTBOUND, windows.GENERIC_READ)
	if err != nil {
		return fmt.Errorf("conpty: create output pipe: %w", err)
	}
	s.output = output
	defer windows.CloseHandle(outWrite)
	if err := windows.CreatePseudoConsole(size, inRead, outWrite, 0, &s.console); err != nil {
		return fmt.Errorf("conpty: create pseudoconsole: %w", err)
	}
	return nil
}

// ConPTY requires synchronous handles. The host ends are overlapped so Go can
// reliably cancel even an I/O operation racing File.Close. Keep both ends
// non-inheritable: ConPTY duplicates its own handles when created.
func newPipe(sa *windows.SecurityAttributes, direction, access uint32) (*os.File, windows.Handle, error) {
	id, err := windows.GenerateGUID()
	if err != nil {
		return nil, 0, err
	}
	name := `\\.\pipe\guixu-conpty-` + id.String()
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, 0, err
	}
	const capacity = 16 << 10
	peer, err := windows.CreateNamedPipe(path, direction|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_REJECT_REMOTE_CLIENTS, 1, capacity, capacity, 0, sa)
	if err != nil {
		return nil, 0, err
	}
	// CreateFile connects to the freshly created instance without a blocking
	// ConnectNamedPipe handshake. There is only one instance of this name.
	const flags = windows.FILE_FLAG_OVERLAPPED | windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION
	host, err := windows.CreateFile(path, access, 0, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		windows.CloseHandle(peer)
		return nil, 0, err
	}
	return os.NewFile(uintptr(host), name), peer, nil
}
