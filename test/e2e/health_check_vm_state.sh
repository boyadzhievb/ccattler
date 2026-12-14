#!/usr/bin/env bash
# health_check_vm_state.sh — decide from a `vmherd status` listing whether the
# health check runs, is skipped or fails (M312, design.md D6). Sourced by
# health_check.sh and by the scratch harness, so it needs no cluster.
#
# Listing format (columns NAME IMAGE IP STATE; STATE can be two words):
#   NAME             IMAGE             IP               STATE
#   ----             -----             --               -----
#   cca-lan-ctrl     ubuntu:resolute   192.168.100.50   running

# Any STATE other than this one counts as stopped (stopped, shut off, not created).
HEALTH_CHECK_RUNNING_STATE="running"

# decide_health_check_vm_state reads a vmherd status listing on stdin and
# prints one decision; the exit status is 0 when the check may go on or skip.
#   run                  every VM runs                (exit 0)
#   skip <names>         every VM is stopped          (exit 0)
#   stopped <names>      some VMs are stopped         (exit 1)
#   empty                no VM is listed              (exit 1)
decide_health_check_vm_state() {
    local vm_name vm_state
    local -a running_names=() stopped_names=()
    while read -r vm_name _ _ vm_state; do
        if [[ -z "$vm_name" || "$vm_name" == "NAME" || "$vm_name" == "----" ]]; then
            continue
        fi
        if [[ "$vm_state" == "$HEALTH_CHECK_RUNNING_STATE" ]]; then
            running_names+=("$vm_name")
        else
            stopped_names+=("$vm_name")
        fi
    done
    if [[ ${#running_names[@]} -eq 0 && ${#stopped_names[@]} -eq 0 ]]; then
        echo "empty"
        return 1
    fi
    if [[ ${#stopped_names[@]} -eq 0 ]]; then
        echo "run"
        return 0
    fi
    if [[ ${#running_names[@]} -eq 0 ]]; then
        echo "skip ${stopped_names[*]}"
        return 0
    fi
    echo "stopped ${stopped_names[*]}"
    return 1
}
