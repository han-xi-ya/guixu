// Package globalkeys receives only WM_HOTKEY notifications for opted-in combinations.
package globalkeys

import (
	"fmt"
	"log"
	"runtime"
	"strconv"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"guixu/internal/hotkey"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	register     = user32.NewProc("RegisterHotKey")
	unregister   = user32.NewProc("UnregisterHotKey")
	waitMessages = user32.NewProc("MsgWaitForMultipleObjects")
	peek         = user32.NewProc("PeekMessageW")
)

var namedKeys = map[string]uintptr{
	"Backspace": 8, "Tab": 9, "Enter": 13, "Pause": 19, "CapsLock": 20,
	"Esc": 27, "Space": 32, "PageUp": 33, "PageDown": 34, "End": 35,
	"Home": 36, "Left": 37, "Up": 38, "Right": 39, "Down": 40,
	"PrintScreen": 44, "Insert": 45, "Delete": 46, "NumLock": 144, "ScrollLock": 145,
}

func virtualKey(key string) uintptr {
	if len(key) == 1 && ((key[0] >= 'A' && key[0] <= 'Z') || (key[0] >= '0' && key[0] <= '9')) {
		return uintptr(key[0])
	}
	if len(key) > 1 && key[0] == 'F' {
		if n, err := strconv.Atoi(key[1:]); err == nil && n >= 1 && n <= 24 {
			return uintptr(0x70 + n - 1)
		}
	}
	return namedKeys[key]
}

func registerKey(id int, combo hotkey.Combo) error {
	vk := virtualKey(combo.Key)
	if vk == 0 {
		return fmt.Errorf("不支持依赖键盘布局的主键 %q", combo.Key)
	}
	mods := uintptr(0x4000) // MOD_NOREPEAT
	if combo.HasMod(hotkey.ModAlt) {
		mods |= 1
	}
	if combo.HasMod(hotkey.ModCtrl) {
		mods |= 2
	}
	if combo.HasMod(hotkey.ModShift) {
		mods |= 4
	}
	if combo.HasMod(hotkey.ModWin) {
		mods |= 8
	}
	if r, _, err := register.Call(0, uintptr(id), mods, vk); r == 0 {
		return fmt.Errorf("RegisterHotKey（键位可能被占用或系统保留）：%w", err)
	}
	return nil
}

// acquire rolls back the successfully registered prefix on any failure.
func acquire(bs []hotkey.Binding, add func(int, hotkey.Combo) error, remove func(int)) (func(), error) {
	n := 0
	release := func() {
		for n > 0 {
			remove(n)
			n--
		}
	}
	for i, b := range bs {
		if err := add(i+1, b.Combo); err != nil {
			release()
			return nil, fmt.Errorf("%s (%s/%s)：%w", b.Combo, b.Owner, b.Desc, err)
		}
		n++
	}
	return release, nil
}

type message struct {
	window         uintptr
	code           uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

// Start returns only after all keys have been registered on the receiving OS thread.
func Start(bs []hotkey.Binding) (func(), error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	ready := make(chan error, 1)
	done := make(chan struct{})
	quit := make(chan struct{})
	jobs := make(chan func(), 16)
	go func() {
		defer close(done)
		runtime.LockOSThread() // Exit locked: never recycle a thread with a stale message queue.
		release, err := acquire(bs, registerKey, func(id int) {
			if r, _, e := unregister.Call(0, uintptr(id)); r == 0 {
				log.Printf("UnregisterHotKey(%d): %v", id, e)
			}
		})
		if err != nil {
			ready <- err
			return
		}
		defer release()
		ready <- nil
		const wmHotkey = 0x0312
		for {
			r, _, e := waitMessages.Call(1, uintptr(unsafe.Pointer(&event)), 0, 0xffffffff, 0x80) // QS_HOTKEY
			if r == 0 {
				return
			}
			if r != 1 {
				log.Printf("热键监听已停止：%v", e)
				return
			}
			for {
				select {
				case <-quit:
					return
				default:
				}
				var m message
				got, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, wmHotkey, wmHotkey, 1)
				if got == 0 {
					break
				}
				if m.code != wmHotkey || m.wparam < 1 || m.wparam > uintptr(len(bs)) {
					continue
				}
				select {
				case jobs <- bs[m.wparam-1].Action:
				default:
					log.Printf("热键 %s：动作队列已满，本次未执行", bs[m.wparam-1].Combo)
				}
			}
		}
	}()
	if err := <-ready; err != nil {
		<-done
		windows.CloseHandle(event)
		return nil, err
	}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-quit:
				return
			case action := <-jobs:
				select {
				case <-quit:
					return
				default:
					action()
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(quit)
		windows.SetEvent(event)
		<-done
		windows.CloseHandle(event)
		<-workerDone
	}), nil
}
