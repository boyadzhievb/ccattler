// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package nerdctltest puts a fake nerdctl on the PATH for tests. Its containers are files, so they outlive
// the runtime that started them, as real containers outlive a killed agent.
package nerdctltest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// script is the fake: the part of nerdctl's commands the runtime uses.
const script = `#!/bin/sh
state="@STATE@"
command="$1"; shift
value() { sed -n "s/^$2=//p" "$state/c/$1/labels"; }
case "$command" in
ps)
  format=""; filter=""
  while [ $# -gt 0 ]; do
    case "$1" in --format) format="$2"; shift ;; --filter) filter="${2#label=}"; shift ;; esac
    shift
  done
  for directory in "$state"/c/*; do
    [ -d "$directory" ] || continue
    name="${directory##*/}"
    [ -n "$filter" ] && ! grep -q "^$filter=" "$directory/labels" && continue
    case "$format" in
    *.Label*) printf '%s\t%s\t%s\n' "$name" "$(value "$name" ccattler.instance.id)" \
      "$(value "$name" ccattler.service.name)" ;;
    *) echo "$name" ;;
    esac
  done ;;
inspect)
  shift; format="$1"; name="$2"
  [ -d "$state/c/$name" ] || { echo "no such object" >&2; exit 1; }
  running=$(cat "$state/c/$name/running")
  case "$format" in
  "{{.State.Running}}") echo "$running" ;;
  "{{.State.OOMKilled}}") echo false ;;
  "{{json .}}")
    status=exited; [ "$running" = true ] && status=running
    mounts=$(sed 's/.*/{"Source":"&"}/' "$state/c/$name/mounts" | paste -sd, -)
    printf '{"State":{"Status":"%s"},"Config":{"Labels":{"ccattler.instance.id":"%s","ccattler.service.name":"%s"}},"Mounts":[%s]}\n' \
      "$status" "$(value "$name" ccattler.instance.id)" "$(value "$name" ccattler.service.name)" "$mounts" ;;
  *) echo "$running||0" ;;
  esac ;;
stop)
  name="$3"; [ -d "$state/c/$name" ] || exit 1
  echo false > "$state/c/$name/running"; echo "stop $name" >> "$state/log" ;;
rm)
  name="$2"; [ -d "$state/c/$name" ] || exit 1
  rm -r "$state/c/$name"; echo "rm $name" >> "$state/log" ;;
run)
  name=""; labels=""; mounts=""
  while [ $# -gt 0 ]; do
    case "$1" in
    --name) name="$2"; shift ;;
    --label) labels="$labels$2
"; shift ;;
    -v) mounts="$mounts${2%%:*}
"; shift ;;
    esac
    shift
  done
  mkdir "$state/c/$name" || exit 1
  printf '%s' "$labels" > "$state/c/$name/labels"
  printf '%s' "$mounts" > "$state/c/$name/mounts"
  echo true > "$state/c/$name/running"; echo "run $name" >> "$state/log" ;;
esac
exit 0
`

// Fake is the state of one fake nerdctl.
type Fake struct {
	directory string // directory holds the containers and the log.
}

// Install puts a fake nerdctl with no containers first on the PATH of the test.
func Install(t *testing.T) *Fake {
	t.Helper()
	fake := &Fake{directory: t.TempDir()}
	binaries := t.TempDir()
	fake.must(t, os.Mkdir(filepath.Join(fake.directory, "c"), 0o700))
	body := strings.ReplaceAll(script, "@STATE@", fake.directory)
	fake.must(t, os.WriteFile(filepath.Join(binaries, "nerdctl"), []byte(body), 0o700)) //nolint:gosec // an executable
	t.Setenv("PATH", binaries+string(os.PathListSeparator)+os.Getenv("PATH"))
	return fake
}

// Add puts a running container there, with "key=value" labels and mounted host paths.
func (fake *Fake) Add(t *testing.T, name string, labels []string, hostPaths ...string) {
	t.Helper()
	directory := filepath.Join(fake.directory, "c", name)
	fake.must(t, os.Mkdir(directory, 0o700))
	fake.must(t, os.WriteFile(filepath.Join(directory, "labels"), lines(labels), 0o600))
	fake.must(t, os.WriteFile(filepath.Join(directory, "mounts"), lines(hostPaths), 0o600))
	fake.must(t, os.WriteFile(filepath.Join(directory, "running"), []byte("true\n"), 0o600))
}

// Names lists the containers, sorted.
func (fake *Fake) Names(t *testing.T) []string {
	t.Helper()
	entries, readError := os.ReadDir(filepath.Join(fake.directory, "c"))
	fake.must(t, readError)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// Log returns the runs, stops and removals in order, such as "stop web-1".
func (fake *Fake) Log() []string {
	content, _ := os.ReadFile(filepath.Join(fake.directory, "log"))
	return strings.FieldsFunc(string(content), func(character rune) bool { return character == '\n' })
}

// must fails the test on an error of the fake's own files.
func (fake *Fake) must(t *testing.T, fileError error) {
	t.Helper()
	if fileError != nil {
		t.Fatal(fileError)
	}
}

// lines joins the entries, each ended by a newline.
func lines(entries []string) []byte {
	var joined strings.Builder
	for _, entry := range entries {
		joined.WriteString(entry + "\n")
	}
	return []byte(joined.String())
}

// Remove takes a container away without a log entry.
func (fake *Fake) Remove(t *testing.T, name string) {
	t.Helper()
	fake.must(t, os.RemoveAll(filepath.Join(fake.directory, "c", name)))
}
