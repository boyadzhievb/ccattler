#!/usr/bin/env bash
# Decides what a Deploy Testbed run executes (M231, design D2, D4, D7). The
# Deploy Testbed runs only by hand since 2026-11-30 (user decision): code pushes
# run the E2E workflow on testbed-100.77 instead. Reads the form inputs from the
# environment and prints key=value lines for $GITHUB_OUTPUT:
#   workload, skip_checks, run_adversarial, adversarial_cases, run_kind
#
# Environment (all optional):
#   WORKLOAD_INPUT        the form's workload choice
#   CHECK_GATE_TLS, CHECK_NODE_FAILURE, CHECK_MULTIPORT, CHECK_WARMZERO,
#   RUN_ADVERSARIAL       "true"/"false" checkboxes (empty = true)
#   ADVERSARIAL_CASES     replay filter (empty = all)
set -euo pipefail

# DEFAULT_WORKLOADS is the manual run's workload set when the form gives none.
DEFAULT_WORKLOADS="airflow,whoami,whoami-multiport,gate-tls"

# WORKLOAD_LIST_PATTERN and CASE_FILTER_PATTERN are what the form's text values
# may contain; anything else (a newline above all) could inject extra output lines.
WORKLOAD_LIST_PATTERN='^[a-z0-9,-]+$'
CASE_FILTER_PATTERN='^[A-Za-z0-9_*?,.-]*$'

# require_pattern stops the selection when value does not match pattern.
require_pattern() {
  local input_name="$1" value="$2" pattern="$3"
  if [[ ! "$value" =~ $pattern ]]; then
    echo "error: $input_name '$value' contains characters outside $pattern" >&2
    exit 1
  fi
}

# checkbox_unticked reports whether a checkbox value means "do not run";
# empty (no form, e.g. an old dispatch) counts as ticked.
checkbox_unticked() {
  [[ "${1:-true}" == "false" ]]
}

# workloads_include_defaults reports whether a workload list ("all" or
# comma-separated) contains every default workload, which a full run needs.
workloads_include_defaults() {
  local workload_list="$1" default_workload
  [[ "$workload_list" == "all" ]] && return 0
  IFS=',' read -r -a default_workloads <<< "$DEFAULT_WORKLOADS"
  for default_workload in "${default_workloads[@]}"; do
    [[ ",$workload_list," == *",$default_workload,"* ]] || return 1
  done
}

workload="" skip_groups=() run_adversarial=true adversarial_cases="" run_kind=full

workload="${WORKLOAD_INPUT:-$DEFAULT_WORKLOADS}"
require_pattern workload "$workload" "$WORKLOAD_LIST_PATTERN"
require_pattern adversarial_cases "${ADVERSARIAL_CASES:-}" "$CASE_FILTER_PATTERN"
checkbox_unticked "${CHECK_GATE_TLS:-}" && skip_groups+=(gate-tls)
checkbox_unticked "${CHECK_NODE_FAILURE:-}" && skip_groups+=(node-failure)
checkbox_unticked "${CHECK_MULTIPORT:-}" && skip_groups+=(multiport)
checkbox_unticked "${CHECK_WARMZERO:-}" && skip_groups+=(warmzero)
checkbox_unticked "${RUN_ADVERSARIAL:-}" && run_adversarial=false
adversarial_cases="${ADVERSARIAL_CASES:-}"
if [[ ${#skip_groups[@]} -gt 0 || "$run_adversarial" == "false" || -n "$adversarial_cases" ]] ||
   ! workloads_include_defaults "$workload"; then
  run_kind=partial
fi

echo "workload=$workload"
echo "skip_checks=$(IFS=','; echo "${skip_groups[*]}")"
echo "run_adversarial=$run_adversarial"
echo "adversarial_cases=$adversarial_cases"
echo "run_kind=$run_kind"
