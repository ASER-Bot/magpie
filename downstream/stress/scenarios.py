"""Concurrent Messages clients and a loopback-only mock upstream."""

import http.client
import json
import os
import re
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

scenario = os.environ["MAGPIE_STRESS"]
limit = int(os.environ["STRESS_LIMIT"])
seen, expected, statuses, times, owners = {}, {}, {}, {}, {}
errors = []
finished = []
parent_done = threading.Event()
lock = threading.Condition()


def marker(job):
    return "JOB_" + job + "_END"


def tags(obj):
    return re.findall(r"JOB_([A-Za-z0-9]+)_END", json.dumps(obj))


def wait_for(job):
    with lock:
        assert lock.wait_for(lambda: seen.get(job, [0])[0], 25), job


class API(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def answer(self, data):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())

    def do_POST(self):
        body = json.loads(
            self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}"
        )
        if "count_tokens" in self.path:
            return self.answer({"input_tokens": 30})
        if not self.path.startswith("/v1/messages"):
            return self.answer({})
        messages = body.get("messages", [])
        labels = tags(messages[-1:]) or tags(messages)
        job = labels[-1] if labels else "untagged"
        kind = self.headers.get("x-claude-code-request-class")
        main = kind == "main"
        with lock:
            seen.setdefault(job, [0, 0, 0])[
                {"main": 0, "auxiliary": 1}.get(kind, 2)
            ] += 1
            if main:
                owners[job] = body.get("pid") or self.headers.get("X-Fixture-Pid")
                unexpected = set(tags(messages)) - expected.get(job, set())
                if unexpected or job not in expected:
                    errors.append((job, "foreign history", sorted(unexpected)))
                if job == "Fork" and (
                    not body.get("resume")
                    or "LeadTools" not in tags(messages)
                    or "LeadEnd" in tags(messages)
                ):
                    errors.append((job, "bad fork"))
                if job == "Big" and "z" * (377 * 1024) not in str(messages):
                    errors.append((job, "truncated"))
                if job.endswith("Pic") and '"type": "image"' not in json.dumps(
                    messages[-1]
                ):
                    errors.append((job, "image lost"))
            lock.notify_all()
        if main and job == "Refuse":
            return self.answer({"refuse": True})
        if main:
            if job == "LateEnd" and not parent_done.wait(20):
                errors.append((job, "parent deadline"))
            time.sleep(
                {"Cancel": 2, "Big": 0.35, "LeadEnd": 0.55, "LateEnd": 0.1}.get(
                    job, 0.22 if scenario == "D" else 0.075
                )
            )
        tools = main and job.endswith("Tools")
        blocks = [{"type": "text", "text": "OK " + marker(job)}]
        if tools:
            blocks = [
                {
                    "type": "tool_use",
                    "id": f"toolu_{job}_{i}",
                    "name": "mcp__tools__Agent",
                    "input": {"part": i},
                }
                for i in (1, 2)
            ]
        reply = {
            "id": "msg_" + str(time.time_ns()),
            "type": "message",
            "role": "assistant",
            "model": "claude-sonnet-4-6",
            "content": blocks,
            "stop_reason": "tool_use" if tools else "end_turn",
            "usage": {"input_tokens": 10, "output_tokens": 6},
        }
        if job == "Cancel":
            try:
                return self.answer(reply)
            except (BrokenPipeError, ConnectionResetError):
                return
        if not body.get("stream"):
            return self.answer(reply)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def emit(name, **kw):
            self.wfile.write(
                (
                    "event: "
                    + name
                    + "\ndata: "
                    + json.dumps(dict(type=name, **kw))
                    + "\n\n"
                ).encode()
            )

        emit("message_start", message=dict(reply, content=[], stop_reason=None))
        for i, b in enumerate(blocks):
            start = dict(b, input={}) if tools else {"type": "text", "text": ""}
            delta = (
                {"type": "input_json_delta", "partial_json": json.dumps(b["input"])}
                if tools
                else {"type": "text_delta", "text": b["text"]}
            )
            emit("content_block_start", index=i, content_block=start)
            emit("content_block_delta", index=i, delta=delta)
            emit("content_block_stop", index=i)
        emit(
            "message_delta",
            delta={"stop_reason": reply["stop_reason"]},
            usage={"output_tokens": 6},
        )
        emit("message_stop")


def server():
    api = ThreadingHTTPServer(("127.0.0.1", 0), API)
    threading.Thread(target=api.serve_forever, daemon=True).start()
    Path("/tmp/api").write_text(f"http://127.0.0.1:{api.server_port} {scenario}")


def text(s):
    return {"type": "text", "text": s}


class Chat:
    def __init__(self, name):
        self.body = {
            "model": "claude-sonnet-4-6",
            "max_tokens": 300,
            "system": "Offline agent " + name,
            "tools": [
                {
                    "name": n,
                    "description": "local test",
                    "input_schema": {
                        "type": "object",
                        "properties": {"part": {"type": "integer"}},
                    },
                }
                for n in ["Agent", "Read" + name]
            ],
            "messages": [],
        }

    def ask(self, job, code=200):
        msgs = self.body["messages"]
        blocks = [text(marker(job))]
        if job == "Big":
            blocks.append(text("z" * (377 * 1024)))
        if job.endswith("Pic"):
            blocks.append(
                {
                    "type": "image",
                    "source": {
                        "type": "base64",
                        "media_type": "image/png",
                        "data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
                    },
                }
            )
        if job == "Summary":
            blocks.append(
                text("Describe your most recent action in 3-5 words. Do not use tools.")
            )
        if msgs and msgs[-1]["content"][0]["type"] == "tool_use":
            result = (
                "Fork started — processing in background "
                if job == "Fork"
                else "Async agent launched successfully. "
            ) + marker(job)
            blocks = [
                {
                    "type": "tool_result",
                    "tool_use_id": b["id"],
                    "content": [text(result)],
                }
                for b in msgs[-1]["content"]
            ]
            if job == "Fork":
                blocks.append(
                    text(
                        "<fork-boilerplate>directive 1: take part 1</fork-boilerplate>"
                    )
                )
        msgs.append({"role": "user", "content": blocks})
        expected[job] = set(tags(msgs))
        start = time.monotonic()
        conn = http.client.HTTPConnection(
            address.split("//")[1], timeout=135 if scenario in ("Slow", "Park") else 45
        )
        conn.request(
            "POST",
            "/v1/messages",
            json.dumps(self.body).encode(),
            {"Job": job, "Content-Type": "application/json"},
        )
        if job == "Cancel":
            wait_for(job)
            conn.close()
            return
        res = conn.getresponse()
        data = res.read()
        conn.close()
        times[job] = round(time.monotonic() - start, 3)
        statuses[job] = res.status
        finished.append(job)
        if job == "Lost" and scenario == "C":
            assert b"resume_failed" in data
        if job == "Refuse":
            assert b"service refused interactive request" in data
        if job == "Probe" and code == 503:
            assert b"claudeRunsMost" in data
        print("RESULT", job, res.status, times[job], flush=True)
        assert res.status == code, (job, res.status, data[:240])
        if code != 200:
            return
        reply = json.loads(data)["content"]
        if job.endswith("Tools"):
            assert [b.get("id") for b in reply if b["type"] == "tool_use"] == [
                f"toolu_{job}_{i}" for i in (1, 2)
            ], job
        else:
            assert tags(reply) == [job], job
        msgs.append({"role": "assistant", "content": reply})


def pair(name, picture=False):
    chat = Chat(name)
    chat.ask(name + "Tools")
    chat.ask(name + "End")
    if picture:
        chat.ask(name + "Pic")


def run():
    global address
    address = Path("/tmp/address").read_text()
    with ThreadPoolExecutor(max_workers=9) as pool:
        if scenario == "A":
            list(pool.map(lambda i: pair("Main" + str(i), True), range(4)))
        if scenario == "D":
            first, second = Chat("First"), Chat("Second")
            list(
                pool.map(
                    lambda c: c.ask(c.body["system"].split()[-1] + "Tools"),
                    [first, second],
                )
            )
            child = pool.submit(pair, "Child")
            # Both parents are parked. Give the third request a chance to queue.
            time.sleep(0.45)
            first.ask("FirstEnd")
            child.result()
            second.ask("SecondEnd")
        if scenario == "B":
            lead = Chat("Lead")
            lead.ask("LeadTools")
            fork = deepcopy(lead)
            workers = [pool.submit(pair, "Early")]
            wait_for("EarlyTools")
            workers.extend(pool.submit(pair, n) for n in ("Late", "Third"))
            workers.append(pool.submit(Chat("Helper").ask, "Summary"))
            wait_for("EarlyEnd")
            parent = pool.submit(lead.ask, "LeadEnd")
            wait_for("LeadEnd")
            workers.append(pool.submit(fork.ask, "Fork"))
            parent.result()
            parent_done.set()
            for f in workers:
                f.result()
            assert (
                finished.index("EarlyEnd")
                < finished.index("LeadEnd")
                < finished.index("LateEnd")
            )
            assert owners["Fork"] != owners["LeadEnd"]
            lead.body["system"] = "Changed instructions"
            lead.ask("Changed")
        if scenario in ("C", "Slow"):
            old = Chat("Old")
            old.ask("Save")
            time.sleep(0.7 if scenario == "C" else 2.5)
            Path("/tmp/fail-resume").touch()
            starts = Path("/tmp/launches").read_text().splitlines()
            old.ask("Lost", 400 if scenario == "C" else 502)
            after = Path("/tmp/launches").read_text().splitlines()
            assert len(after) == len(starts) + 1 and after[-1].endswith(" resume")
            assert not Path("/tmp/fail-resume").exists()
        if scenario == "C":
            workers = [pool.submit(Chat(n).ask, n) for n in ("Cancel", "Big")]
            wait_for("Big")
            workers += [pool.submit(Chat(n).ask, n) for n in ("Small", "Tiny", "Quick")]
            Chat("Same").ask("Refuse", 400)
            Chat("Same").ask("Retry")
            for f in workers:
                f.result()
        if scenario in ("C", "Park"):
            if scenario == "C":
                assert owners["Retry"] != owners["Refuse"]
                assert not Path("/proc", str(owners["Cancel"])).exists(), (
                    "canceled process survived"
                )
            held = [Chat("Wait" + str(i)) for i in range(2)]
            for i, c in enumerate(held):
                c.ask(f"Wait{i}Tools")
            Chat("Probe").ask("Probe", 503 if scenario == "C" and limit == 2 else 200)
            for i, c in enumerate(held):
                c.ask(f"Wait{i}End")

    if scenario != "Park":
        for job, pid in owners.items():
            if job.endswith("Tools"):
                assert pid and pid == owners[job[:-5] + "End"], (
                    "lost parent",
                    job,
                    owners,
                )
