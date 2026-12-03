package service

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var thumbnailCgroupDirs = func() []string {
	data, _ := os.ReadFile("/proc/self/cgroup")
	const root = "/sys/fs/cgroup"
	for _, line := range strings.Split(string(data), "\n") {
		path, ok := strings.CutPrefix(line, "0::/")
		if !ok {
			continue
		}
		dir := filepath.Join(root, filepath.Clean("/"+path))
		var dirs []string
		for ; dir != root; dir = filepath.Dir(dir) {
			dirs = append(dirs, dir)
		}
		return append(dirs, root)
	}
	return nil
}()

func systemThumbnailMemory() thumbnailMemory {
	mem := thumbnailMemory{total: 1024 * thumbMiB, available: 512 * thumbMiB}
	data, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || (key != "MemTotal" && key != "MemAvailable") {
			continue
		}
		kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
		if err != nil {
			continue
		}
		if key == "MemTotal" {
			mem.total = kb * 1024
		} else {
			mem.available = kb * 1024
		}
	}
	for _, dir := range thumbnailCgroupDirs {
		limit, ok := readMemoryBytes(filepath.Join(dir, "memory.max"))
		if !ok {
			continue
		}
		mem.total = min(mem.total, limit)
		if used, ok := readMemoryBytes(filepath.Join(dir, "memory.current")); ok {
			// Cold file cache is reclaimable. A node serving large originals
			// can otherwise appear permanently full after reads finish.
			mem.available = min(mem.available, limit-used+inactiveFileBytes(dir))
		}
	}
	return mem
}

func readMemoryBytes(path string) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return value, err == nil
}

func inactiveFileBytes(dir string) int64 {
	data, _ := os.ReadFile(filepath.Join(dir, "memory.stat"))
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "inactive_file "); ok {
			n, _ := strconv.ParseInt(value, 10, 64)
			return n
		}
	}
	return 0
}
