package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func acquireLock(path string, pid int) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create %s: %v", filepath.Dir(path), err)}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot open %s: %v", path, err)}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder := readPid(f)
		_ = f.Close()
		if holder == "" {
			return nil, playerError("another rq command is running")
		}
		return nil, playerError("another rq command is running (pid %s)", holder)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(pid)+"\n"), 0)
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func readPid(f *os.File) string {
	// the holder writes its pid just after taking the lock, so the file can be briefly empty
	for range 20 {
		buf := make([]byte, 32)
		n, _ := f.ReadAt(buf, 0)
		if s := strings.TrimSpace(string(buf[:n])); s != "" {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ""
}
