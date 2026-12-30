//go:build windows

package gui

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

func TestWin32StructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(notifyIconDataW{}); got != 952 {
			t.Fatalf("notifyIconDataW size on 64-bit = %d, want 952", got)
		}
		if got := unsafe.Sizeof(msg{}); got != 48 {
			t.Fatalf("msg size on 64-bit = %d, want 48", got)
		}
		if got := unsafe.Sizeof(wndClassExW{}); got != 80 {
			t.Fatalf("wndClassExW size on 64-bit = %d, want 80", got)
		}
	} else {
		if got := unsafe.Sizeof(notifyIconDataW{}); got != 936 {
			t.Fatalf("notifyIconDataW size on 32-bit = %d, want 936", got)
		}
	}
}

func TestQueueTrayAndCloseConcurrent(t *testing.T) {
	a := &app{
		trayCh:   make(chan trayOp, 8),
		trayStop: make(chan struct{}),
		trayDone: make(chan struct{}),
	}
	go func() {
		defer close(a.trayDone)
		for range a.trayCh {
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				a.queueTray(trayOp{kind: trayOpModify, tip: fmt.Sprintf("tip-%d-%d", id, j)})
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		a.closeTray()
		a.closeTray() // idempotente
	}()
	wg.Wait()
}

func TestAppendLogLineRedactionAndCap(t *testing.T) {
	a := &app{}
	a.appendLogLine("tailscale up --authkey=tskey-auth-supersecret")
	if strings.Contains(a.logText, "supersecret") {
		t.Fatalf("secret leaked into UI log: %s", a.logText)
	}

	longLine := strings.Repeat("x", 4096)
	for i := 0; i < 30; i++ {
		a.appendLogLine(fmt.Sprintf("linha-%02d %s", i, longLine))
	}
	if len(a.logText) > maxUILogBytes {
		t.Fatalf("UI log exceeded cap: got %d bytes, max %d", len(a.logText), maxUILogBytes)
	}
	if !strings.Contains(a.logText, "linha-29") {
		t.Fatalf("most recent line missing after truncation")
	}
}
