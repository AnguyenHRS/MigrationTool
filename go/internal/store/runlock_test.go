package store

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestRunLock: a writable store is held by one Open at a time; read-only opens are not
// blocked; Close frees it.
func TestRunLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second writable open: %v, want ErrLocked", err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("read-only open while a run holds the store: %v", err)
	}
	ro.Close()
	if other, err := Open(filepath.Join(filepath.Dir(path), "other.db")); err != nil {
		t.Errorf("another store must not be blocked: %v", err)
	} else {
		other.Close()
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatalf("open after Close: %v", err)
	}
	b.Close()
}

// TestRunLockOtherProcess: a run in another process blocks this one, and its lock is gone
// once that process ends, even when it never called Close (a crash).
func TestRunLockOtherProcess(t *testing.T) {
	if os.Getenv("RUNLOCK_HOLD") != "" {
		if _, err := Open(os.Getenv("RUNLOCK_HOLD")); err != nil {
			os.Exit(2)
		}
		os.Stdout.WriteString("held\n")
		bufio.NewReader(os.Stdin).ReadString('\n') // until the parent says go
		os.Exit(0)                                 // no Close: the OS must free the lock
	}
	path := filepath.Join(t.TempDir(), "store.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunLockOtherProcess$")
	cmd.Env = append(os.Environ(), "RUNLOCK_HOLD="+path)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "held\n" {
		t.Fatalf("child did not take the lock: %q", line)
	}
	if _, err := Open(path); !errors.Is(err, ErrLocked) {
		t.Errorf("open while another process holds the store: %v, want ErrLocked", err)
	}
	stdin.Write([]byte("go\n"))
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open after the other process ended without Close: %v", err)
	}
	s.Close()
}
