package service

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var globalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func systemThumbnailMemory() thumbnailMemory {
	var status struct {
		length, load               uint32
		totalPhys, availPhys       uint64
		totalPage, availPage       uint64
		totalVirtual, availVirtual uint64
		availExtended              uint64
	}
	status.length = uint32(unsafe.Sizeof(status))
	if ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return thumbnailMemory{total: 1024 * thumbMiB, available: 512 * thumbMiB}
	}
	return thumbnailMemory{total: int64(status.totalPhys), available: int64(status.availPhys)}
}
