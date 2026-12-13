package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

var openMessageBox = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

func notifyOpenFailure(reason string) {
	if err := openMessageBox.Find(); err != nil {
		return
	}
	title, err := syscall.UTF16PtrFromString(openNotificationTitle)
	if err != nil {
		return
	}
	body, err := syscall.UTF16PtrFromString(reason)
	if err != nil {
		return
	}
	const mbIconError = 0x10 // MB_OK | MB_ICONERROR
	_, _, _ = openMessageBox.Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), mbIconError)
	runtime.KeepAlive(title)
	runtime.KeepAlive(body)
}
