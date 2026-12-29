"""Invoked through the gateway's temporary 'claude' executable."""

import json
import os
import re
import sys
import time
import urllib.request
import uuid
from pathlib import Path

args = [a.replace("/out/gateway.test", "/out/magpie") for a in sys.argv[1:]]
if args[:1] == ["auth"]:
    print(
        '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'
    )
    sys.exit()
resume = "--resume" in args
with open("/tmp/launches", "a") as log:
    print(
        os.getpid(),
        "print" if {"-p", "--print"}.intersection(args) else "interactive",
        "resume" if resume else "new",
        file=log,
    )
url, scenario = Path("/tmp/api").read_text().split()
if scenario == "D":
    real = "/out/package/claude"
    os.environ.pop("CLAUDE_CODE_OAUTH_TOKEN", None)
    os.environ.update(
        ANTHROPIC_CUSTOM_HEADERS=f"X-Fixture-Pid: {os.getpid()}",
        ANTHROPIC_BASE_URL=url,
        DISABLE_AUTOUPDATER="1",
        ANTHROPIC_API_KEY="sk-ant-api03-fake-0123456789abcdefghijklmnop",
        CLAUDE_CODE_GATEWAY_HINT_HEADERS="1",
    )
    os.execv(real, [real] + args)


def arg(key):
    return args[args.index(key) + 1]


def post(endpoint, body):
    req = urllib.request.Request(
        endpoint,
        json.dumps(body).encode(),
        {"Content-Type": "application/json", "x-claude-code-request-class": "main"},
    )
    return json.load(urllib.request.urlopen(req, timeout=150))


def emit(**kw):
    print(json.dumps(kw, separators=(",", ":")), flush=True)


def event(name, **kw):
    emit(type="stream_event", event=dict(type=name, **kw))


sid = (
    arg("--resume")
    if resume
    else arg("--session-id")
    if "--session-id" in args
    else str(uuid.uuid4())
)
project = re.sub("[^a-zA-Z0-9]", "-", os.getcwd())
file = Path(os.environ["CLAUDE_CONFIG_DIR"], "projects", project, sid + ".jsonl")
file.parent.mkdir(parents=True, exist_ok=True)
if resume and Path("/tmp/fail-resume").exists():
    Path("/tmp/fail-resume").unlink()
    if scenario == "Slow":
        time.sleep(120)
    sys.exit(1)
if resume and not file.exists():
    sys.exit("missing session")
file.touch()
history = [
    json.loads(line)["message"]
    for line in file.read_text().splitlines()
    if json.loads(line).get("message", {}).get("role") in ("user", "assistant")
]


def save(msg):
    history.append(msg)
    row = {
        "type": msg["role"],
        "uuid": str(uuid.uuid4()),
        "sessionId": sid,
        "message": msg,
    }
    with file.open("a") as out:
        print(json.dumps(row, separators=(",", ":")), file=out)
    return row


emit(type="system", subtype="init", session_id=sid)
for line in sys.stdin:
    row = json.loads(line)
    if row["type"] == "control_request":
        emit(
            type="control_response",
            response={"subtype": "success", "request_id": row["request_id"]},
        )
        continue
    if row["type"] != "user":
        continue
    user = row["message"]
    while True:
        save(user)
        reply = post(
            url + "/v1/messages",
            {"messages": history, "pid": os.getpid(), "resume": resume},
        )
        if reply.get("refuse"):
            emit(
                type="result",
                subtype="error_during_execution",
                is_error=True,
                api_error_status=400,
                result="API Error: 400 Third-party apps now draw from your extra usage, not your plan limits. Add more at claude.ai/settings/usage and keep going.",
            )
            sys.exit(1)
        blocks = reply["content"]
        event("message_start", message=dict(reply, content=[], stop_reason=None))
        tools = []
        for i, block in enumerate(blocks):
            if block["type"] == "tool_use":
                tools.append(block)
                start, delta = (
                    dict(block, input={}),
                    {
                        "type": "input_json_delta",
                        "partial_json": json.dumps(block["input"]),
                    },
                )
            else:
                start, delta = (
                    {"type": "text", "text": ""},
                    {"type": "text_delta", "text": block["text"]},
                )
            event("content_block_start", index=i, content_block=start)
            event("content_block_delta", index=i, delta=delta)
            event("content_block_stop", index=i)
        emit(**save(reply))
        event(
            "message_delta",
            delta={"stop_reason": reply["stop_reason"]},
            usage={"output_tokens": 5},
        )
        event("message_stop")
        if not tools:
            emit(
                type="result",
                subtype="success",
                is_error=False,
                result=blocks[0]["text"],
            )
            break
        endpoint = (
            Path(json.loads(arg("--mcp-config"))["mcpServers"]["tools"]["args"][1])
            .read_text()
            .strip()
        )
        results = []
        for tool in tools:
            got = post(
                endpoint,
                {
                    "tool_call_id": tool["id"],
                    "name": tool["name"].split("__")[-1],
                    "arguments": tool["input"],
                },
            )
            results.append(
                {
                    "type": "tool_result",
                    "tool_use_id": tool["id"],
                    "content": got["content"],
                }
            )
        user = {"role": "user", "content": results}
