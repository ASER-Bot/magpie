"""Sample only the processes in this disposable PID namespace."""

import json
import os
import re
import subprocess
import threading
import time
import traceback
import urllib.request
from pathlib import Path

import scenarios as test

cg = Path("/sys/fs/cgroup")


def events():
    return dict(
        line.split() for line in (cg / "memory.events").read_text().splitlines()
    )


def processes():
    rows = {}
    for directory in Path("/proc").glob("[0-9]*"):
        try:
            fields = (directory / "stat").read_text().rsplit(")", 1)[1].split()
            rows[int(directory.name)] = (
                int(fields[1]),
                fields[0],
                int(fields[21]) * os.sysconf("SC_PAGE_SIZE"),
            )
        except (FileNotFoundError, ProcessLookupError):
            continue
    return rows


assert set(os.listdir("/sys/class/net")) == {"lo"}
before = events()
test.server()
failed = []


def clients():
    try:
        for _ in range(300):
            if Path("/tmp/address").exists():
                break
            time.sleep(0.05)
        test.run()
    except Exception:  # noqa: BLE001 - propagate worker failures after process cleanup
        failed.append(traceback.format_exc())
    finally:
        if Path("/tmp/address").exists():
            urllib.request.urlopen(
                Path("/tmp/address").read_text() + "/stop", timeout=5
            ).close()


if test.scenario == "D":
    assert (
        json.loads(Path("/out/package/package.json").read_text())["version"]
        == "2.1.337"
    )
log = Path("/tmp/gateway.log")
p = subprocess.Popen(
    [
        "/out/gateway.test",
        "-test.run",
        "^TestClaudeOfflineStress$",
        "-test.v",
        "-test.timeout=180s",
    ],
    stdout=log.open("w"),
    stderr=subprocess.STDOUT,
)
worker = threading.Thread(target=clients, daemon=True)
worker.start()
trees = {}
peak = current = processes_peak = 0
while p.poll() is None:
    rows = processes()
    sizes = {}
    for pid, (parent, state, rss) in rows.items():
        root = pid
        while parent in rows and parent not in (1, p.pid):
            root = parent
            parent = rows[root][0]
        if parent == p.pid:
            sizes[root] = sizes.get(root, 0) + rss
    for root, size in sizes.items():
        trees[root] = max(trees.get(root, 0), size)
    peak = max(peak, len(sizes))
    processes_peak = max(processes_peak, len(rows) - 3)  # init, monitor, test
    current = max(current, int((cg / "memory.current").read_text()))
    time.sleep(0.025)
for _ in range(100):
    left = {
        pid: state
        for pid, (_, state, _) in processes().items()
        if pid not in (1, os.getpid())
    }
    if not left:
        break
    time.sleep(0.02)
oom = {k: int(v) - int(before[k]) for k, v in events().items() if k.startswith("oom")}
output = log.read_text()
print(output)
memory = {
    "peak_trees": peak,
    "peak_descendants": processes_peak,
    "tree_peak_MiB": {k: round(v / 1048576, 1) for k, v in trees.items()},
    "current_max_MiB": round(current / 1048576, 1),
    "peak_MiB": round(int((cg / "memory.peak").read_text()) / 1048576, 1),
    "oom": oom,
    "remaining": left,
}
print("MEMORY", json.dumps(memory))
worker.join(5)
launches = Path("/tmp/launches").read_text().splitlines()
print("LAUNCH", launches)
print("ARRIVALS", json.dumps(test.seen, sort_keys=True), "OWNERS", test.owners)
print("ERRORS", test.errors, *failed)
turns = {
    job: int(code)
    for job, code in re.findall(r"^TURN (\w+) (\d+)", output, re.MULTILINE)
}
for job in test.expected:
    test.seen.setdefault(job, [0, 0, 0])
report = {
    "scenario": test.scenario,
    "limit": test.limit,
    "launches": len(launches),
    "memory": memory,
    "room": re.findall(r"had room after (\S+)", output),
    "startup": re.findall(r"had its start's turn after (\S+)", output),
    "arrivals": test.seen,
    "status": turns,
    "elapsed_s": test.times,
}
print("REPORT", json.dumps(report, sort_keys=True))
assert turns == {**test.statuses, **({"Cancel": 499} if test.scenario == "C" else {})}
assert set(turns) == set(test.expected)
assert "WARNING: DATA RACE" not in output
for bad in [
    "matching turn is still in flight",
    "shelf_unavailable",
    "prior refusal",
    "input unconfirmed",
]:
    assert bad not in output, bad
if test.scenario == "B":
    assert "TURN Summary 200 canceled=false summary=true" in output
    assert "in a branch of their run" in output
if test.scenario == "Park" and test.limit == 2:
    assert output.count("waiting on tool results since") == 1
    assert launches[-1].endswith(" resume")
else:
    assert "waiting on tool results since" not in output
if test.scenario == "Slow":
    assert "resume=true" in output and "ok=false" in output
for job in test.expected:
    count = (
        0
        if job == "Lost"
        or (job == "Probe" and test.scenario == "C" and test.limit == 2)
        else 1
    )
    assert test.seen[job][0] == count, job
    assert not test.seen[job][2], job
    if test.scenario != "D":
        assert not test.seen[job][1], job
assert not any(" print " in row for row in launches)
raise SystemExit(
    p.returncode
    or int(
        bool(left or failed or test.errors or worker.is_alive()) or any(oom.values())
    )
)
