// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_mounts.go reads the kernel's mount tables: is a directory mounted in another mount namespace than
// the machine's own (M374 D4)? Directories are compared by device and path within it, never by host path.
package runtime

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// mountEntry is one line of a mount table.
type mountEntry struct {
	device string   // device is "major:minor" of the file system.
	root   string   // root is the directory within the file system that is mounted.
	point  string   // point is where it is mounted.
	shared []string // shared are the peer groups it shares or receives mounts with.
}

// The fields of a mountinfo line before the optional ones.
const (
	mountInfoDeviceField = 2 // mountInfoDeviceField is "major:minor".
	mountInfoRootField   = 3 // mountInfoRootField is the root within the file system.
	mountInfoPointField  = 4 // mountInfoPointField is the mount point.
	mountInfoFirstFree   = 6 // mountInfoFirstFree is where the optional fields begin.
)

// parseMountInfo reads a mount table in the form of /proc/{pid}/mountinfo.
func parseMountInfo(content string) []mountEntry {
	var entries []mountEntry
	for line := range strings.Lines(content) {
		fields := strings.Fields(line)
		if len(fields) < mountInfoFirstFree {
			continue
		}
		entry := mountEntry{device: fields[mountInfoDeviceField], root: unescapeMountPath(fields[mountInfoRootField]),
			point: unescapeMountPath(fields[mountInfoPointField])}
		for _, field := range fields[mountInfoFirstFree:] {
			if field == "-" {
				break
			}
			if tag, group, tagged := strings.Cut(field, ":"); tagged && (tag == "shared" || tag == "master") {
				entry.shared = append(entry.shared, group)
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

// unescapeMountPath decodes the octal escapes of spaces, tabs, newlines and backslashes.
func unescapeMountPath(path string) string {
	if !strings.Contains(path, `\`) {
		return path
	}
	var decoded strings.Builder
	for index := 0; index < len(path); index++ {
		if path[index] == '\\' && index+3 < len(path) {
			if code, parseError := strconv.ParseUint(path[index+1:index+4], 8, 8); parseError == nil {
				decoded.WriteByte(byte(code))
				index += 3
				continue
			}
		}
		decoded.WriteByte(path[index])
	}
	return decoded.String()
}

// isWithin reports whether the path is the directory or lies inside it.
func isWithin(path string, directory string) bool {
	return path == directory || strings.HasPrefix(path, strings.TrimSuffix(directory, "/")+"/")
}

// directoryInFileSystem names the directory as the mount tables do: by device and path within the file system.
// The mount that serves it is the one with the longest mount point above it.
func directoryInFileSystem(own []mountEntry, directory string) (string, string, bool) {
	var serving mountEntry
	found := false
	for _, entry := range own {
		if isWithin(directory, entry.point) && (!found || len(entry.point) >= len(serving.point)) {
			serving, found = entry, true
		}
	}
	if !found {
		return "", "", false
	}
	relative, relativeError := filepath.Rel(serving.point, directory)
	if relativeError != nil {
		return "", "", false
	}
	return serving.device, filepath.Join(serving.root, relative), true
}

// mountsDirectory reports whether another namespace's table has the directory, or one inside it, mounted. A
// copy of the machine's own mount, at the same place and in its peer group, is the machine's.
func mountsDirectory(own []mountEntry, other []mountEntry, device string, root string) bool {
	return slices.ContainsFunc(other, func(entry mountEntry) bool {
		if entry.device != device || !isWithin(entry.root, root) {
			return false
		}
		return !slices.ContainsFunc(own, func(mine mountEntry) bool {
			return mine.device == entry.device && mine.root == entry.root && mine.point == entry.point &&
				slices.ContainsFunc(mine.shared, func(group string) bool { return slices.Contains(entry.shared, group) })
		})
	})
}
