package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

const logPrefix = "guixu-window-"

// Only closed-vocabulary events go to disk; never pass a diagnostic or user input.
type windowEvent uint8

const (
	windowOpened windowEvent = iota
	windowHidden
	windowRestored
	windowClosed
	windowQuitRequested
	windowTrayMenuStopped
	windowLoopReturned
	windowLoopFailed
	windowTaskbarMigrated
	windowTaskbarMigrateFailed
)

func writeWindowEvent(root *os.Root, now time.Time, event windowEvent) error {
	name := logPrefix + now.Format(time.DateOnly) + ".log"
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("日志目标不是常规文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, now.Format(time.RFC3339), [...]string{
		"opened", "hidden", "restored", "closed", "quit_requested", "tray_menu_stopped",
		"loop_returned", "loop_failed", "taskbartb_migrated", "taskbartb_migrate_failed",
	}[event])
	return errors.Join(err, f.Close())
}

func pruneWindowLogs(root *os.Root, now time.Time, days int) error {
	files, err := root.Open(".")
	if err != nil {
		return err
	}
	defer files.Close()
	entries, err := files.ReadDir(-1)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	var failures error
	for _, e := range entries {
		name := e.Name()
		date, ok := strings.CutPrefix(name, logPrefix)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		date, ok = strings.CutSuffix(date, ".log")
		if !ok || date >= cutoff {
			continue
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			continue
		}
		failures = errors.Join(failures, root.Remove(name))
	}
	return failures
}

// writeWindowMem 往同一本窗口日志追一行堆现场（GUIXU_MEMLOG=1 才有人调）：
// 机主问"内存怎么越来越多"时，用数据分家——Go 堆多大、runtime 向 OS 要了
// 多少、GC 跑了多少轮，看趋势就知道是垃圾堆积还是图形面的底。
func writeWindowMem(root *os.Root, now time.Time) error {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	name := logPrefix + now.Format(time.DateOnly) + ".log"
	f, err := root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s mem heap=%.1fMB sys=%.1fMB stack=%.1fMB gc=%d\n",
		now.Format(time.RFC3339),
		float64(ms.HeapInuse)/(1<<20), float64(ms.Sys)/(1<<20), float64(ms.StackInuse)/(1<<20), ms.NumGC)
	return errors.Join(err, f.Close())
}
