#!/usr/bin/env bash
# build_proc_exec_termination.sh regenerates runtime/testdata/proc_exec_termination, a recorded /proc tree for
# TestExecTerminationSetGuards (M311 D6). Run it from this directory; the output is committed, the script
# documents how each process is meant to be read. Layout, as in /proc:
#   <pid>/stat       "pid (comm) state ppid pgrp session ... starttime(22) ..."
#   <pid>/cmdline    NUL separated arguments        <pid>/environ  NUL separated KEY=VALUE
#   <pid>/ns/pid     symlink to a stand-in file; the same file means the same PID namespace
#   <pid>/fd/<n>     symlink to a stand-in file for the pipe; the same file means the same pipe
#   <pid>/fdinfo/<n> "flags:" line in octal (0100000 read end, 0100001 write end)
# Stand-in files live in .fixture/; they are what `stat` of a symlink reaches. Pipes are FIFOs the test creates at run time.
set -euo pipefail
root="proc_exec_termination"
rm -rf "$root"
mkdir -p "$root/.fixture"
# The pipe stand-ins (.fixture/pipe-*) are not stored: git cannot hold FIFOs, so the test makes them with mkfifo.
for standin in ns-container ns-host; do : > "$root/.fixture/$standin"; done

# Markers (CCA_EXEC_ID values) of the exec identities the test builds.
M1=11111111111111111111111111111111   # main exec, first process 300
M3=33333333333333333333333333333333   # older pipe writer exec, first process 800
M5=55555555555555555555555555555555   # container init exec, first process 900
M6=66666666666666666666666666666666   # reused pid exec, live process 600 (its first process 400 was reused)
M7=77777777777777777777777777777777   # unanchored session exec, live process 610 (its first process 700 is gone)

# proc <pid> <comm> <ppid> <session> <start ticks> <namespace> <marker or -> <cmdline words...>
proc() {
  local pid="$1" comm="$2" ppid="$3" session="$4" ticks="$5" ns="$6" marker="$7"; shift 7
  local dir="$root/$pid"
  mkdir -p "$dir/ns" "$dir/fd" "$dir/fdinfo"
  # fields 1-21, starttime as field 22, then fields 23-52 as zeros
  printf '%s (%s) S %s %s %s 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 %s %s\n' \
    "$pid" "$comm" "$ppid" "$pid" "$session" "$ticks" "$(printf '0 %.0s' $(seq 1 30))" > "$dir/stat"
  printf '%s\0' "$@" > "$dir/cmdline"
  if [ "$marker" = "-" ]; then printf 'PATH=/usr/bin\0' > "$dir/environ"; else printf 'PATH=/usr/bin\0CCA_EXEC_ID=%s\0' "$marker" > "$dir/environ"; fi
  ln -s "../../.fixture/ns-$ns" "$dir/ns/pid"
}
# holds <pid> <fd> <pipe> <r|w>
holds() {
  local dir="$root/$1"
  ln -s "../../.fixture/pipe-$3" "$dir/fd/$2"
  if [ "$4" = "w" ]; then printf 'pos:\t0\nflags:\t0100001\nmnt_id:\t1\n' > "$dir/fdinfo/$2"
  else printf 'pos:\t0\nflags:\t0100000\nmnt_id:\t1\n' > "$dir/fdinfo/$2"; fi
}

# The container: host namespace shim 100 (reads every exec pipe), init 200 (older than every exec).
proc 100 containerd-shim 1 100 900 host - containerd-shim
shim_fd=10
for held in P1 P2 P4 P5 P6 P7 PO PI; do holds 100 "$shim_fd" "$held" r; shim_fd=$((shim_fd + 1)); done
proc 200 sleep 100 200 1000 container - sleep 3600
holds 200 1 PI w

# Exec 1 (marker M1, first process 300): session 300 holds 300, 301, 303, 304; 302 left the session but is
# marked and holds the pipe; 304 is a child of 301 that started its own session.
proc 300 sh 100 300 5000 container "$M1" sh -c 'yes & yes'
holds 300 1 P1 w; holds 300 2 P2 w
proc 301 yes 300 300 5001 container "$M1" yes
holds 301 1 P1 w
proc 302 'y) R 1 1 1 (es' 200 302 5002 container "$M1" yes
holds 302 1 P1 w
proc 303 sleep 300 300 5003 container - sleep 600
proc 304 sleep 301 304 5004 container - sleep 700
# Outside the guarantee: a marked process in another PID namespace that holds the pipe, the bystander yes.
proc 500 yes 1 500 5010 host "$M1" yes
holds 500 1 P1 w
proc 310 yes 200 310 1100 container - yes bystander

# reused pid (marker M6): PID 400 was recorded at start tick 7000; it now is another process started at 9000,
# with a child. Neither may be signalled. 600 is the exec's live process (marked, writes its pipe P6, which
# the shim reads and no older process writes), so the routine must still kill it.
proc 400 sleep 200 400 9000 container - sleep 99
proc 401 sleep 400 400 9001 container - sleep 98
proc 600 sh 100 600 6500 container "$M6" sh -c 'yes'
holds 600 1 P6 w

# unanchored session (marker M7): the first process 700 is gone (no /proc/700); 710 and 720 sit in its old
# session 700 and may not be signalled. 610 is the exec's live process (marked, writes its pipe P7), so the
# routine must still kill it.
proc 610 sh 100 610 5100 container "$M7" sh -c 'yes'
holds 610 1 P7 w
proc 710 sleep 200 700 8000 container - sleep 97
proc 720 sleep 200 700 8001 container - sleep 96

# older pipe writer (marker M3, first process 800): its stderr is the pipe PO that the older logger 810 also
# writes, so PO is not the exec's; 820 is younger and holds PO; 830 holds the exec's own pipe P4.
proc 800 sh 100 800 6000 container "$M3" sh -c 'yes >/log & exec yes'
holds 800 1 P4 w; holds 800 2 PO w
proc 810 logger 200 810 1200 container - logger
holds 810 1 PO w
proc 820 yes 200 820 6002 container - yes
holds 820 1 PO w
proc 830 yes 200 830 6001 container - yes
holds 830 1 P4 w

# container init (marker M5, first process 900): the container's init 200 also writes the exec's pipe P5.
proc 900 sh 100 900 7000 container "$M5" sh -c yes
holds 900 1 P5 w
holds 200 3 P5 w
