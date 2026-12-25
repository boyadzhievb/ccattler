#!/usr/bin/env python3
"""Records which containers run with which host paths mounted, and judges the records (M358, deploy-run:exclusive-volume-no-overlap).

The records come from containerd alone (its events and task lists, in every namespace), never from CCattler's facts.
  watch OUT                          on a node, as root: one JSON line per observation until it is stopped
  judge SPEC FILE...                 anywhere: SPEC is JSON on stdin or a file, FILE one node's records; exit 0 only when
                                     no two containers ran on one directory at the same time and nothing was missed
SPEC: {"volumes": {name: host path}, "control": path, "runs": {path: least number of container runs}, "until": {file: epoch}}
A volume is one volume on every machine: runs on two nodes are compared too, with CLOCK_TOLERANCE for their clocks.
"""
import json
import os
import subprocess
import sys
import threading
import time
from datetime import datetime

BEAT_SECONDS = 10      # pause between two task lists, each also a sign of life
LARGEST_GAP = 60       # seconds without a sign of life after which the records are not complete
CLOCK_TOLERANCE = 2.0  # seconds that two nodes' clocks may differ; a closer order on two nodes is not decided
CONTAINERD = ["ctr"]   # the client that reads containerd


def ask(*arguments):
    """Runs a reading ctr command; None when it fails or does not answer."""
    try:
        done = subprocess.run(CONTAINERD + list(arguments), capture_output=True, text=True, timeout=20)
    except subprocess.TimeoutExpired:
        return None
    return done.stdout if done.returncode == 0 else None


def directory_id(path):
    """The directory's device and inode, so that a symlink or a second bind mount is recognised; None when it does not answer."""
    try:
        done = subprocess.run(["stat", "-L", "-c", "%d:%i", path], capture_output=True, text=True, timeout=5)
    except subprocess.TimeoutExpired:
        return None
    return done.stdout.strip() if done.returncode == 0 else None


class Watcher:
    """Writes starts, exits and running containers of one node."""

    def __init__(self, out):
        self.out, self.lock, self.mounts = out, threading.Lock(), {}

    def write(self, **fact):
        with self.lock:
            self.out.write(json.dumps(fact) + "\n")

    def mounts_of(self, namespace, container):
        """The container's bind mount sources as [path, resolved path, directory ID]; None when they cannot be read."""
        key = (namespace, container)
        if self.mounts.get(key) is None:
            info = ask("-n", namespace, "containers", "info", container)
            try:
                listed = json.loads(info)["Spec"].get("mounts") or []
            except (TypeError, KeyError, ValueError):
                return None
            sources = {m["source"] for m in listed if m.get("source") and
                       (m.get("type") == "bind" or {"bind", "rbind"} & set(m.get("options") or []))}
            self.mounts[key] = [[s, os.path.realpath(s), directory_id(s)] for s in sorted(sources) if not os.path.isfile(s)]
        return self.mounts[key]

    def follow_events(self):
        """Records starts and exits from containerd's event stream; its end is recorded, because events are lost then."""
        while True:
            events = subprocess.Popen(CONTAINERD + ["events"], stdout=subprocess.PIPE, text=True)
            self.write(event="stream", t=time.time())
            for line in events.stdout:
                self.record(line)
            self.write(event="stream_lost", t=time.time())
            time.sleep(1)

    def record(self, line):
        """Records one event line: "date time zone name namespace topic {json}"."""
        head, brace, body = line.partition("{")
        words = head.split()
        if not brace or len(words) < 4:
            return
        namespace, topic, fact = words[-2], words[-1], json.loads(brace + body)
        container = fact.get("container_id") or fact.get("id")
        if topic == "/containers/create":
            self.mounts.pop((namespace, container), None)
            self.mounts_of(namespace, container)  # read early: a short container may be gone when it has started
        elif topic == "/tasks/start":
            self.write(event="start", t=stamp(words), c=namespace + "/" + container, mounts=self.mounts_of(namespace, container))
        elif topic == "/tasks/exit" and fact.get("id", container) == container:
            self.write(event="exit", t=stamp(words), c=namespace + "/" + container, status=fact.get("exit_status", 0))

    def list_running(self):
        """Records the running containers of every namespace, or that they cannot be listed."""
        running, namespaces = [], ask("namespaces", "ls", "-q")
        began = time.time()
        for namespace in (namespaces or "").split():
            tasks = ask("-n", namespace, "tasks", "ls")
            if tasks is None:
                namespaces = None
                break
            for line in tasks.splitlines()[1:]:
                words = line.split()
                if len(words) >= 3 and words[2] == "RUNNING":
                    running.append([namespace + "/" + words[0], self.mounts_of(namespace, words[0])])
        if namespaces is None:
            self.write(event="unanswered", t=began)
        else:
            self.write(event="running", t=began, ended=time.time(), containers=running)


def stamp(words):
    """The event's time as seconds since the epoch; containerd prints it in the node's zone with its offset."""
    return datetime.strptime(words[0] + " " + words[1][:15] + " " + words[2], "%Y-%m-%d %H:%M:%S.%f %z").timestamp()


def watch(path):
    with open(path, "a", buffering=1) as out:
        watcher = Watcher(out)
        threading.Thread(target=watcher.follow_events, daemon=True).start()
        time.sleep(1)  # the stream first: what starts meanwhile is seen by at least one of the two
        while True:
            watcher.list_running()
            time.sleep(BEAT_SECONDS)


def uses(mounts, directory, directory_ids):
    """Whether one of the mounts is the directory, a parent or a child of it, by path or by identity."""
    def inside(left, right):
        return left == right or left.startswith(right.rstrip("/") + "/")
    return any(inside(p, directory) or inside(directory, p) for source, real, _ in mounts for p in (source, real)) or \
        any(identity in directory_ids for _, _, identity in mounts if identity)


def read_runs(name, lines, until):
    """Turns one node's records into container runs [container, start, end, mounts] and the reasons why they are not complete."""
    live, runs, problems, beat, missing = {}, [], [], None, {}
    facts = sorted((json.loads(line) for line in lines if line.strip()), key=lambda fact: fact["t"])
    for fact in facts:
        event, now, container = fact["event"], fact["t"], fact.get("c")
        if event == "start":
            if container in live:
                problems.append(f"{name}: {container} started again at {clock(now)} without a recorded end")
            live[container] = [container, now, None, fact["mounts"]]
            runs.append(live[container])
        elif event == "exit" and container in live:
            live.pop(container)[2] = now
        elif event == "stream_lost":
            problems.append(f"{name}: containerd's event stream broke at {clock(now)}")
        elif event == "running":
            if beat and now - beat > LARGEST_GAP:
                problems.append(f"{name}: nothing recorded for {now - beat:.0f} s before {clock(now)}")
            beat = now
            listed = {c: mounts for c, mounts in fact["containers"]}
            for container in [c for c in listed if c not in live]:
                if any(r[0] == container and r[2] and r[2] >= now for r in runs):
                    continue
                later = [f for f in facts if f.get("c") == container and now <= f["t"] <= fact["ended"] + 1]
                if later:
                    continue  # it started or ended while the list was made: its event says when
                live[container] = [container, now, None, listed[container]]
                runs.append(live[container])
            for container in [c for c in live if c not in listed and live[c][1] < now]:
                missing[container] = missing.get(container, 0) + 1
                if missing[container] == 2:
                    problems.append(f"{name}: the end of {container} before {clock(now)} was not recorded")
            missing = {c: n for c, n in missing.items() if c in live and c not in listed}
    if beat is None or until - beat > LARGEST_GAP:
        problems.append(f"{name}: the records end {'before they began' if beat is None else f'{until - beat:.0f} s too early'}")
    return runs, problems


def users_of(runs, directory):
    """One node's runs that used the directory, in the order of their starts."""
    identities = {i for run in runs for source, real, i in run[3] or [] if i and directory in (source, real)}
    return sorted((run for run in runs if run[3] is not None and uses(run[3], directory, identities)), key=lambda run: run[1])


def overlaps_among(users):
    """The pairs of [node, run] that ran at the same time; a pair on two nodes also when their order is within the tolerance."""
    users = sorted(users, key=lambda user: user[1][1])
    return [(first, second) for n, first in enumerate(users) for second in users[n + 1:]
            if first[1][2] is None or second[1][1] < first[1][2] + (0 if first[0] == second[0] else CLOCK_TOLERANCE)]


def clock(seconds):
    return datetime.fromtimestamp(seconds).strftime("%H:%M:%S.%f")[:12]


def judge(spec, files):
    """Prints the findings; returns whether the property was shown."""
    findings, runs_of = [], {}
    for path in files:
        name = os.path.basename(path)
        with open(path) as records:
            runs_of[name], problems = read_runs(name, records, spec["until"][name])
        problems += [f"{name}: the mounts of {run[0]} (started {clock(run[1])}) could not be read" for run in runs_of[name] if run[3] is None]
        findings += ["INCOMPLETE: " + problem for problem in problems]
        print(f"{name}: {len(runs_of[name])} container runs seen")

    def users(directory):
        return [(name, run) for name, runs in runs_of.items() for run in users_of(runs, directory)]

    for volume, directory in sorted(spec["volumes"].items()):
        used = users(directory)
        print(f"volume {volume}: {len(used)} container runs")
        for (first_node, first), (second_node, second) in overlaps_among(used):
            together = min(first[2] or spec["until"][first_node], second[2] or spec["until"][second_node]) - second[1]
            findings.append(f"OVERLAP: volume {volume}: {second[0]} started on {second_node} at {clock(second[1])} while {first[0]}"
                            f" still ran on {first_node}, together for {together:.3f} s")
    if spec.get("control") and not overlaps_among(users(spec["control"])):
        findings.append("BLIND: the two containers started together on purpose were not reported")
    for path, least in spec.get("runs", {}).items():
        if len(users(path)) < least:
            findings.append(f"BLIND: {len(users(path))} container runs seen on {path}, the test made at least {least}")
    print("\n".join(findings))
    return not findings


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "watch":
        watch(sys.argv[2])
    elif len(sys.argv) >= 4 and sys.argv[1] == "judge":
        with (sys.stdin if sys.argv[2] == "-" else open(sys.argv[2])) as source:
            wanted = json.load(source)
        sys.exit(0 if judge(wanted, sys.argv[3:]) else 1)
    else:
        sys.exit(__doc__)
