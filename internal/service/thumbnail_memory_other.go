//go:build !linux && !windows

package service

func systemThumbnailMemory() thumbnailMemory {
	return thumbnailMemory{total: 1024 * thumbMiB, available: 512 * thumbMiB}
}
