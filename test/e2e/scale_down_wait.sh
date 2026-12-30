#!/usr/bin/env bash
# The wait after a check has scaled its test services to 0, shared by the check files that source it. Uses their
# fetch_cluster_status.

# scale_down_wait waits until the status lists no instance of the services. Arguments: time limit and poll interval in
# seconds, the instance state that does not count ("" for none), the services. Returns 1 at the time limit; a failed or
# empty status answer never counts as no instance.
scale_down_wait() {
    local timeout_seconds="$1" poll_seconds="$2" ignored_state="$3" status_json count deadline
    shift 3
    deadline=$((SECONDS + timeout_seconds))
    while true; do
        if status_json=$(fetch_cluster_status); then
            count=$(jq --arg ignored "$ignored_state" \
                '[.instances[]? | select((.service | IN($ARGS.positional[])) and ($ignored == "" or .state != $ignored))]
                    | length' --args "$@" <<< "$status_json")
            [[ "$count" != "0" ]] || return 0
        fi
        [[ $SECONDS -lt $deadline ]] || return 1
        sleep "$poll_seconds"
    done
}
